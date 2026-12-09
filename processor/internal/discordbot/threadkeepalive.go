package discordbot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// threadKeepAlive keeps Poracle-managed Discord threads alive by
// unarchiving them on a schedule. Runs one sweep at startup, then on a
// timer at the configured cadence. The sweeper is independent of
// autocreate — it scans humans rows of type discord:thread, so it
// covers manual !channel add, interactive !autocreate, and bulk sync
// equally.
type threadKeepAlive struct {
	bot      *Bot
	interval time.Duration
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// keepAliveTickerDuration converts the [discord]
// thread_keep_alive_interval_hours config into a Duration, applying
// the upper-bound clamp (168h = 7d) and treating zero/negative as
// "disabled".
func keepAliveTickerDuration(hours int) time.Duration {
	if hours <= 0 {
		return 0
	}
	if hours > 168 {
		hours = 168
	}
	return time.Duration(hours) * time.Hour
}

// startThreadKeepAlive spawns the background sweeper. Returns a stop
// function that cancels the goroutine and waits for it to exit. Returns
// a no-op stop fn when keep-alive is disabled.
func startThreadKeepAlive(b *Bot, interval time.Duration) func() {
	if interval <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	k := &threadKeepAlive{bot: b, interval: interval, cancel: cancel}
	k.wg.Add(1)
	go k.run(ctx)
	return func() {
		cancel()
		k.wg.Wait()
	}
}

func (k *threadKeepAlive) run(ctx context.Context) {
	defer k.wg.Done()

	// Run once immediately at startup — a processor that was down for
	// >7 days needs everything revived on first run.
	k.sweep(ctx)

	t := time.NewTicker(k.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			k.sweep(ctx)
		}
	}
}

func (k *threadKeepAlive) sweep(ctx context.Context) {
	if k.bot == nil || k.bot.Humans == nil || k.bot.rest == nil {
		return
	}
	threads, err := k.bot.Humans.ListByType(bot.TypeDiscordThread)
	if err != nil {
		log.Warnf("thread keep-alive: list discord:thread humans: %v", err)
		return
	}
	if len(threads) == 0 {
		return
	}

	// Build a threadID → parentID map from the two in-process caches to avoid
	// a REST round-trip per thread. We collect under each cache's mutex once,
	// then release before doing per-thread work.

	// 1. threadCache (picker-button / interactive !autocreate flow).
	parents := k.bot.threadCache.parentByThread()

	// 2. autocreateSync cache (bulk-sync / autocreate.json on disk).
	// Take the global mu briefly to copy out the IDs, then release.
	k.bot.autocreateSync.mu.Lock()
	for _, ruleState := range k.bot.autocreateSync.cache {
		if ruleState == nil {
			continue
		}
		for _, fs := range ruleState.Fences {
			if fs == nil {
				continue
			}
			// Each thread sits under a specific parent channel — look
			// the parent up by name in fs.ChannelIDs, falling back to
			// the master for single-channel templates / legacy caches
			// where ChannelIDs may be empty.
			for chName, labelMap := range fs.ThreadIDs {
				parentID := fs.ChannelIDs[chName]
				if parentID == "" {
					parentID = fs.ChannelID
				}
				if parentID == "" {
					continue
				}
				for _, tid := range labelMap {
					if tid != "" {
						if _, exists := parents[tid]; !exists {
							parents[tid] = parentID
						}
					}
				}
			}
		}
	}
	k.bot.autocreateSync.mu.Unlock()

	// Resolve parent channel for each managed thread.
	// Use the cache where possible; fall back to a channel lookup only for threads
	// neither cache knows about (e.g. those registered via legacy !channel add).
	parentsToWalk := map[string]bool{}
	for _, h := range threads {
		if parentID, ok := parents[h.ID]; ok {
			parentsToWalk[parentID] = true
			continue
		}
		ch, err := k.bot.fetchChannel(h.ID)
		if err != nil {
			log.Debugf("thread keep-alive: Channel(%s): %v (likely deleted, skipping)", h.ID, err)
			continue
		}
		parents[h.ID] = ch.ParentID
		parentsToWalk[ch.ParentID] = true
	}

	// For each unique parent, page through its archived private threads
	// and unarchive any whose ID is in our managed set.
	managed := map[string]bool{}
	for _, h := range threads {
		managed[h.ID] = true
	}
	for parentID := range parentsToWalk {
		if ctx.Err() != nil {
			return
		}
		k.revivePrivateArchived(ctx, parentID, managed, parents)
	}
}

// revivePrivateArchived pages through the archived private threads of one
// parent channel, unarchiving any thread whose ID is in `managed`.
// `parents` is threadID → parentID for managed threads (used to find
// which threads to disable when the parent is detected as gone).
func (k *threadKeepAlive) revivePrivateArchived(ctx context.Context, parentID string, managed map[string]bool, parents map[string]string) {
	// A parent ID that is not a snowflake names no channel: treat it as the
	// 404 below, without a request.
	pid, ok := disgoutil.ParseID(parentID)
	if !ok {
		k.cleanupDeadThreadsUnder(parentID, parents, managed)
		log.Warnf("thread keep-alive: parent channel %q is not a valid ID; cleaned up affected threads", parentID)
		return
	}
	var before time.Time // zero: first page, no "before" parameter
	const pageLimit = 100
	for {
		if ctx.Err() != nil {
			return
		}
		page, err := k.bot.rest.GetPrivateArchivedThreads(pid, before, pageLimit)
		if err != nil {
			// Parent gone? Discord returns 404 (Unknown Channel, code 10003).
			// A 404 here is permanent — the threads under this parent can
			// never be revived — so delete the orphaned thread rows and
			// purge them from both caches. Leaving them would make the
			// sweeper re-walk this dead parent (and re-warn) every pass.
			if disgoutil.RESTStatus(err) == 404 {
				k.cleanupDeadThreadsUnder(parentID, parents, managed)
				log.Warnf("thread keep-alive: parent channel %s is gone (HTTP 404); cleaned up affected threads", parentID)
				return
			}
			log.Warnf("thread keep-alive: ThreadsPrivateArchived(%s): %v", parentID, err)
			return
		}
		if page == nil {
			return
		}
		for _, thread := range page.Threads {
			threadID := disgoutil.IDString(thread.ID())
			if !managed[threadID] {
				continue
			}
			f := false
			if _, err := k.bot.rest.UpdateChannel(thread.ID(), discord.GuildThreadUpdate{Archived: &f}); err != nil {
				log.Warnf("thread keep-alive: unarchive %s: %v", threadID, err)
				continue
			}
			log.Infof("thread keep-alive: unarchived %s under %s", threadID, parentID)
		}
		if !page.HasMore || len(page.Threads) == 0 {
			return
		}
		// Page using the oldest thread's archive timestamp. A thread
		// without one ends paging (a zero "before" would restart from the
		// first page).
		oldest := page.Threads[len(page.Threads)-1]
		if oldest.ThreadMetadata.ArchiveTimestamp.IsZero() {
			return
		}
		before = oldest.ThreadMetadata.ArchiveTimestamp
	}
}

// cleanupDeadThreadsUnder finds every managed thread whose recorded parent
// is parentID — a channel confirmed gone in Discord (HTTP 404) — deletes
// its humans row and tracking, purges it from both in-process caches, and
// posts an admin notice listing what was removed.
//
// A 404 (Unknown Channel) is permanent: the parent is gone, so its threads
// can never be revived. The previous behaviour only set admin_disable and
// deferred cleanup to "reconciliation next pass", but reconciliation only
// scans enabled discord:channel rows — it never saw the disabled
// discord:thread rows, so the rows lingered forever and the sweeper
// re-warned every interval. Deleting here makes the cleanup actually happen
// and stops the recurring notice (the rows and cache entries are gone, so
// the dead parent is no longer walked on subsequent sweeps).
func (k *threadKeepAlive) cleanupDeadThreadsUnder(parentID string, parents map[string]string, managed map[string]bool) {
	var deleted []string
	for tid, pid := range parents {
		if pid != parentID || !managed[tid] {
			continue
		}
		if err := k.bot.Humans.Delete(tid); err != nil {
			log.Warnf("thread keep-alive: delete dead thread %s: %v", tid, err)
			continue
		}
		deleted = append(deleted, tid)
	}
	if len(deleted) == 0 {
		return
	}

	// Purge the dead threads from both caches so the next sweep doesn't
	// resurrect the parent walk and the on-disk cache files reflect reality.
	// threadCache keys threads under the master channel (== parentID in the
	// picker flow); the autocreate-sync cache keys them under their host
	// channel. Each purge is a no-op for threads it doesn't own.
	if k.bot.threadCache != nil && k.bot.threadCache.removeMaster(parentID) {
		if err := k.bot.threadCache.save(); err != nil {
			log.Warnf("thread keep-alive: save thread cache after purge: %v", err)
		}
	}
	if k.bot.autocreateSync != nil {
		if n, err := k.bot.autocreateSync.purgeThreadsUnderParent(parentID, syncCachePath(k.bot.Cfg.BaseDir)); err != nil {
			log.Warnf("thread keep-alive: purge autocreate cache for parent %s: %v", parentID, err)
		} else if n > 0 {
			log.Infof("thread keep-alive: purged %d autocreate-cache thread(s) under dead parent %s", n, parentID)
		}
	}

	k.bot.PostAdminNotice(fmt.Sprintf(
		":wastebasket: Thread keep-alive: master channel `%s` is gone in Discord (HTTP 404). Deleted %d orphaned managed thread(s) and their tracking: `%s`.",
		parentID, len(deleted), strings.Join(deleted, "`, `"),
	))
}
