package server

import (
	"context"
	"time"

	"github.com/ogen-go/ogen/sse"

	"github.com/savid/skeleton/api/rest"
)

const (
	// streamKeepalive is shorter than common proxy idle timeouts.
	streamKeepalive = 15 * time.Second
	// streamRetry is the reconnect delay sent to clients, in milliseconds.
	streamRetry = 2000
)

// StreamEvents sends complete snapshots, so reconnecting needs no resume cursor.
func (a *operations) StreamEvents(context.Context) (*rest.StreamEventsOK, error) {
	return &rest.StreamEventsOK{
		Events: a.sendHealth,
		KeepAlive: func(ctx context.Context, sender rest.StreamEventsOKSender) error {
			// ogen supplies the colon. Keep the spec's ": ping" comment.
			return sse.KeepAliveEvery(ctx, sender, streamKeepalive, " ping")
		},
	}, nil
}

func (a *operations) sendHealth(ctx context.Context, sender rest.StreamEventsOKSender) error {
	event := rest.StreamEventsOKEvent{Type: "health", Data: *a.health(), Retry: rest.NewOptInt(streamRetry)}
	if err := sender.Send(ctx, event); err != nil {
		return err
	}

	ticker := time.NewTicker(a.streamInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.shutdown:
			return nil
		case <-ticker.C:
			if err := sender.Send(ctx, rest.StreamEventsOKEvent{Type: "health", Data: *a.health()}); err != nil {
				return err
			}
		}
	}
}
