package server

import (
	"context"
	"time"

	"github.com/ogen-go/ogen/sse"

	"github.com/savid/skeleton/api/rest"
)

// StreamEvents sends complete snapshots, so reconnecting needs no resume cursor.
func (a *operations) StreamEvents(context.Context) (*rest.StreamEventsOK, error) {
	return &rest.StreamEventsOK{
		Events: a.sendHealth,
		KeepAlive: func(ctx context.Context, sender rest.StreamEventsOKSender) error {
			// ogen supplies the colon. Keep the spec's ": ping" comment.
			return sse.KeepAliveEvery(ctx, sender, 15*time.Second, " ping")
		},
	}, nil
}

func (a *operations) sendHealth(ctx context.Context, sender rest.StreamEventsOKSender) error {
	event := rest.StreamEventsOKEvent{Type: "health", Data: *a.health(), Retry: rest.NewOptInt(2000)}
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
