package discordbot

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

const gatewayRetryInterval = time.Minute

// The reconnect loop (retryUntilConnected) waits reconnectRetryInterval
// before its first attempt and doubles the wait after each failure up to
// reconnectMaxInterval. Vars so tests can shorten them.
var (
	reconnectRetryInterval = gatewayRetryInterval
	reconnectMaxInterval   = 10 * time.Minute
)

// reconnectSleep waits d or until ctx ends. A var so tests can record the
// waits without sleeping.
var reconnectSleep = sleepCtx

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// openWithRetry covers the initial connection. disgo's gateway Open already
// retries a dropped or refused connection with backoff until ctx ends, but
// building the client (the /gateway URL lookup) can fail before that, and a
// failure the gateway gives up on is checked here once more. Return a fully
// initialized bot even when the caller runs this connection in the background.
func openWithRetry(ctx context.Context, open func() error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := open()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || !retryableGatewayError(err) {
			return err
		}

		log.Warnf("Discord gateway failed to connect: %v; retrying in %s", err, gatewayRetryInterval)
		if err := sleepCtx(ctx, gatewayRetryInterval); err != nil {
			return err
		}
	}
}

// burnsIdentify reports whether err is a gateway stop or failure that spent
// an IDENTIFY without producing a session: close codes 4010-4014 (bad shard,
// sharding required, bad API version, invalid or disallowed intents) and a
// payload disgo could not decode. Retrying these quickly would only use up
// Discord's IDENTIFY budget (about 1000 a day, after which the token is
// reset, which also stops alert delivery).
func burnsIdentify(err error) bool {
	if errors.Is(err, discord.ErrGatewayPayload) {
		return true
	}
	var closeErr *websocket.CloseError
	return errors.As(err, &closeErr) && closeErr.Code >= 4010 && closeErr.Code <= 4014
}

// reconnectBackoff returns the wait before the next reconnect attempt, given
// the previous wait (0 before the first) and the error that ended the last
// connection or attempt: the cap for an error that burns an IDENTIFY,
// otherwise reconnectRetryInterval doubling up to reconnectMaxInterval.
func reconnectBackoff(prev time.Duration, err error) time.Duration {
	if burnsIdentify(err) {
		return reconnectMaxInterval
	}
	if prev <= 0 {
		return reconnectRetryInterval
	}
	return min(prev*2, reconnectMaxInterval)
}

// retryUntilConnected is the connect loop run after the gateway stopped for
// good (stopErr) once connected. It retries every error, including those the
// startup loop treats as permanent: a revoked token or disallowed intents can
// be fixed in the Developer Portal without a restart, as discordgo's endless
// retries allowed. It waits before every attempt (reconnectBackoff), so the
// IDENTIFYs it spends stay well inside Discord's daily budget. It returns nil
// once connected (or already connected), or ctx's error.
func retryUntilConnected(ctx context.Context, stopErr error, open func(context.Context) error) error {
	var delay time.Duration
	last := stopErr
	for {
		delay = reconnectBackoff(delay, last)
		if err := reconnectSleep(ctx, delay); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err := open(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || errors.Is(err, discord.ErrGatewayAlreadyConnected) {
			return nil
		}
		log.Warnf("Discord gateway failed to reconnect: %v; retrying in %s", err, reconnectBackoff(delay, err))
		last = err
	}
}

// retryableGatewayError reports whether a failed connection attempt is worth
// retrying. A malformed token, a 401/403 from the REST API, an already-open
// gateway, an undecodable payload, and the gateway close codes Discord marks
// as not reconnectable are permanent.
func retryableGatewayError(err error) bool {
	if errors.Is(err, discord.ErrNoBotToken) ||
		errors.Is(err, discord.ErrInvalidBotToken) ||
		errors.Is(err, discord.ErrGatewayAlreadyConnected) ||
		errors.Is(err, discord.ErrGatewayPayload) {
		return false
	}
	switch disgoutil.RESTStatus(err) {
	case http.StatusUnauthorized, http.StatusForbidden:
		return false
	}
	var restErr *rest.Error
	var closeErr *websocket.CloseError
	switch {
	case errors.As(err, &restErr):
		return true
	case errors.As(err, &closeErr):
		// Discord marks these gateway close codes as non-reconnectable:
		// https://docs.discord.com/developers/topics/opcodes-and-status-codes#gateway-close-event-codes
		return gateway.CloseEventCodeByCode(closeErr.Code).Reconnect
	}
	// Building the client decodes the application ID out of the token: a
	// token that doesn't decode is permanent. Anything else from the build (a
	// network error on the /gateway lookup) is transient.
	var buildErr *clientBuildError
	if errors.As(err, &buildErr) {
		var b64Err base64.CorruptInputError
		var numErr *strconv.NumError
		if errors.As(err, &b64Err) || errors.As(err, &numErr) {
			return false
		}
	}
	return true
}

// ReportStartupError logs a failed gateway start. In split-bot mode (a
// [discord] command_token is set) it is fatal: the operator asked for a
// separate command bot, and quietly running without it would hide a typo,
// a revoked token or missing intents. In single-bot mode alerts still go out
// over REST, so the failure is only a warning.
func ReportStartupError(err error, splitBot bool, fatalf, warnf func(format string, args ...any)) {
	if splitBot {
		fatalf("Discord command_token failed to start the gateway bot: %v — fix the token or unset [discord] command_token to fall back to single-bot operation", err)
		return
	}
	warnf("Discord bot failed to start: %v", err)
}
