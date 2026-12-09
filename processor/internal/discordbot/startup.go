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

// reconnectRetryInterval is the wait between attempts of the reconnect loop
// (retryUntilConnected). A var so tests can shorten it.
var reconnectRetryInterval = gatewayRetryInterval

// openWithRetry covers the initial connection. disgo's gateway Open already
// retries a dropped or refused connection with backoff until ctx ends, but
// building the client (the /gateway URL lookup) can fail before that, and a
// failure the gateway gives up on is checked here once more. Return a fully
// initialized bot even when the caller runs this connection in the background.
func openWithRetry(ctx context.Context, open func() error) error {
	return connectLoop(ctx, func(context.Context) error { return open() }, retryableGatewayError, gatewayRetryInterval)
}

// retryUntilConnected is the connect loop run after the gateway stopped for
// good once connected. It retries every error, including those the startup
// loop treats as permanent: a revoked token or disallowed intents can be
// fixed in the Developer Portal without a restart, as discordgo's endless
// retries allowed. It returns nil once connected (or already connected), or
// ctx's error.
func retryUntilConnected(ctx context.Context, open func(context.Context) error) error {
	err := connectLoop(ctx, open, func(err error) bool {
		return !errors.Is(err, discord.ErrGatewayAlreadyConnected)
	}, reconnectRetryInterval)
	if errors.Is(err, discord.ErrGatewayAlreadyConnected) {
		return nil
	}
	return err
}

// connectLoop calls open until it succeeds, it fails with an error retryable
// rejects, or ctx ends, waiting interval between attempts.
func connectLoop(ctx context.Context, open func(context.Context) error, retryable func(error) bool, interval time.Duration) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := open(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || !retryable(err) {
			return err
		}

		log.Warnf("Discord gateway failed to connect: %v; retrying in %s", err, interval)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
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
