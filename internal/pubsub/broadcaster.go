package pubsub

import "context"

type Broadcaster interface {
	Publish(ctx context.Context, channel string, delta any) error
}
