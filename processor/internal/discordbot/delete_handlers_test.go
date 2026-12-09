package discordbot

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// fakeExecer records Exec calls and reports rows rows affected.
type fakeExecer struct {
	queries []string
	args    [][]any
	rows    int64
	err     error
}

func (f *fakeExecer) Exec(query string, args ...any) (sql.Result, error) {
	f.queries = append(f.queries, query)
	f.args = append(f.args, args)
	if f.err != nil {
		return nil, f.err
	}
	return fakeResult(f.rows), nil
}

type fakeResult int64

func (r fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error) { return int64(r), nil }

// TestOnChannelDelete_DisablesRegistered: a deleted channel admin-disables
// its discord:channel row and posts an admin notice; a deleted thread does
// the same for its discord:thread row. No notice when nothing was
// registered, and none on a DB error.
func TestOnChannelDelete_DisablesRegistered(t *testing.T) {
	for _, tc := range []struct{ humanType, kind string }{
		{"discord:channel", "channel"},
		{"discord:thread", "thread"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			db := &fakeExecer{rows: 1}
			var notices []string
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")

			if len(db.queries) != 1 || !strings.HasPrefix(db.queries[0], "UPDATE humans SET admin_disable = 1") {
				t.Fatalf("queries = %v", db.queries)
			}
			if got := db.args[0]; len(got) != 2 || got[0] != "123" || got[1] != tc.humanType {
				t.Errorf("args = %v, want [123 %s]", got, tc.humanType)
			}
			want := ":wastebasket: Discord " + tc.kind + " `alerts` (`123`) was deleted — auto-disabled the registered tracking row."
			if len(notices) != 1 || notices[0] != want {
				t.Errorf("notices = %q, want %q", notices, want)
			}

			db = &fakeExecer{rows: 0}
			notices = nil
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")
			if len(db.queries) != 1 || len(notices) != 0 {
				t.Errorf("unregistered: queries=%d notices=%v", len(db.queries), notices)
			}

			db = &fakeExecer{err: errors.New("db down")}
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")
			if len(notices) != 0 {
				t.Errorf("DB error posted a notice: %v", notices)
			}
		})
	}
}

// With no DB nothing happens (and nothing panics).
func TestDisableDeletedTarget_NoDB(t *testing.T) {
	disableDeletedTarget(nil, func(string) { t.Error("notice without a DB") }, "discord:channel", "channel", "1", "x")
	b := &Bot{}
	if b.dbExecer() != nil {
		t.Error("dbExecer must be a nil interface without a DB")
	}
}
