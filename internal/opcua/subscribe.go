package opcua

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/gopcua/opcua/ua"
)

// Subscription has the server look at a set of points at one rate, and say
// when one of them changes.
//
// The library has subscriptions too. They do not show the keep-alives, and
// without them a subscription that the server forgot looks like a plant where
// nothing changes.
type Subscription struct {
	c     *Client
	id    uint32
	every time.Duration
	take  func(handle int, v Value)
	ended func(error)
	// silence is how long a subscription in good health can say nothing.
	silence time.Duration

	// Under the lock of the client.
	points map[uint32]Point
	items  map[uint32]uint32 // the server's number for each
	heard  time.Time
}

// Subscribe makes a subscription. take receives the changes, in their order,
// and ended is called once when the server stops sending them although the
// session goes on; neither may block, nor call the client.
func (c *Client) Subscribe(ctx context.Context, every time.Duration, take func(handle int, v Value), ended func(error)) (*Subscription, error) {
	// The server speaks at least this often, change or no change.
	sign := min(max(c.cfg.Timeout, time.Second), 10*time.Second)
	interval := min(every, sign)
	count := func(interval time.Duration) uint32 { return uint32(math.Ceil(float64(sign) / float64(interval))) }
	resp, err := call[*ua.CreateSubscriptionResponse](ctx, c, &ua.CreateSubscriptionRequest{
		RequestedPublishingInterval: ms(interval), RequestedMaxKeepAliveCount: count(interval), RequestedLifetimeCount: 12 * count(interval),
		MaxNotificationsPerPublish: atOnce, PublishingEnabled: true})
	if err != nil {
		return nil, err
	}
	revised, keepAlive := time.Duration(resp.RevisedPublishingInterval*float64(time.Millisecond)), resp.RevisedMaxKeepAliveCount
	if revised > 0 && time.Duration(keepAlive)*revised > 2*sign && keepAlive > count(revised) {
		// A server slower than asked keeps the count: a sign of life every 50
		// intervals of a second instead of a tenth.
		m, err := call[*ua.ModifySubscriptionResponse](ctx, c, &ua.ModifySubscriptionRequest{SubscriptionID: resp.SubscriptionID,
			RequestedPublishingInterval: ms(revised), RequestedMaxKeepAliveCount: count(revised), RequestedLifetimeCount: 12 * count(revised),
			MaxNotificationsPerPublish: atOnce})
		if err == nil {
			revised, keepAlive = time.Duration(m.RevisedPublishingInterval*float64(time.Millisecond)), m.RevisedMaxKeepAliveCount
		}
	}
	s := &Subscription{c: c, id: resp.SubscriptionID, every: every, take: take, ended: ended, points: map[uint32]Point{},
		items: map[uint32]uint32{}, heard: time.Now(),
		silence: 2*time.Duration(keepAlive)*revised + c.cfg.Timeout}
	c.mu.Lock()
	c.subs[s.id] = s
	c.mu.Unlock()
	select {
	case c.added <- struct{}{}:
	default:
	}
	return s, nil
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// Monitor adds points, each with a handle that is its own, or has the server
// look again at one it had something against since. The first value of each
// arrives by itself. The answer says what the server has against the ones it
// does not take.
func (s *Subscription) Monitor(ctx context.Context, handles []int, points []Point) ([]error, error) {
	var old []uint32
	s.c.mu.Lock()
	for i, h := range handles {
		handle := uint32(h) //nolint:gosec // the id of a tag
		s.points[handle] = points[i]
		if item, ok := s.items[handle]; ok {
			old = append(old, item)
			delete(s.items, handle)
		}
	}
	s.c.mu.Unlock()
	// Servers count the items, and have a limit.
	if err := batches(len(old), &s.c.maxMonitor, func(from, to int) error {
		_, err := call[*ua.DeleteMonitoredItemsResponse](ctx, s.c, &ua.DeleteMonitoredItemsRequest{SubscriptionID: s.id, MonitoredItemIDs: old[from:to]})
		return err
	}); err != nil {
		return nil, err
	}
	refused := make([]error, len(points))
	err := batches(len(points), &s.c.maxMonitor, func(from, to int) error {
		req := &ua.CreateMonitoredItemsRequest{SubscriptionID: s.id, TimestampsToReturn: ua.TimestampsToReturnSource}
		for i := from; i < to; i++ {
			// A queue of one: of the changes between two notifications only the
			// last counts, as it does between two readings.
			req.ItemsToCreate = append(req.ItemsToCreate, &ua.MonitoredItemCreateRequest{ItemToMonitor: points[i].read(),
				MonitoringMode: ua.MonitoringModeReporting, RequestedParameters: &ua.MonitoringParameters{
					ClientHandle: uint32(handles[i]), SamplingInterval: ms(s.every), QueueSize: 1, DiscardOldest: true}}) //nolint:gosec // as above
		}
		resp, err := call[*ua.CreateMonitoredItemsResponse](ctx, s.c, req)
		if err != nil {
			return err
		}
		if len(resp.Results) != to-from {
			return fmt.Errorf("the server answered with %d results to a request to monitor %d points", len(resp.Results), to-from)
		}
		s.c.mu.Lock()
		defer s.c.mu.Unlock()
		for i, r := range resp.Results {
			if isBad(r.StatusCode) {
				refused[from+i] = statusError(codeOf(r.StatusCode))
			} else {
				s.items[uint32(handles[from+i])] = r.MonitoredItemID //nolint:gosec // as above
			}
		}
		return nil
	})
	return refused, err
}

// Unsubscribe ends every subscription.
func (c *Client) Unsubscribe(ctx context.Context) {
	var ids []uint32
	c.mu.Lock()
	for id := range c.subs {
		ids = append(ids, id)
	}
	clear(c.subs)
	c.mu.Unlock()
	c.deleteSubscriptions(ctx, ids)
}

func (c *Client) deleteSubscriptions(ctx context.Context, ids []uint32) {
	if len(ids) > 0 && c.Err() == nil {
		_, _ = call[*ua.DeleteSubscriptionsResponse](ctx, c, &ua.DeleteSubscriptionsRequest{SubscriptionIDs: ids})
	}
}

// forget takes a dead subscription off, unless it was ended on purpose.
func (s *Subscription) forget(cause error) {
	s.c.mu.Lock()
	there := s.c.subs[s.id] == s
	delete(s.c.subs, s.id)
	s.c.mu.Unlock()
	if there && s.c.Err() == nil {
		go s.c.deleteSubscriptions(context.Background(), []uint32{s.id}) // the server may not know that it is dead
		s.ended(cause)
	}
}

// subscriptions are the ones there are now.
func (c *Client) subscriptions() []*Subscription {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Subscription, 0, len(c.subs))
	for _, s := range c.subs {
		out = append(out, s)
	}
	return out
}

func (c *Client) endSilent() {
	for _, s := range c.subscriptions() {
		c.mu.Lock()
		quiet := time.Since(s.heard)
		c.mu.Unlock()
		if quiet > s.silence {
			s.forget(fmt.Errorf("the server has sent neither changes nor signs of life for %s", quiet.Round(time.Second)))
		}
	}
}

// publish has one request for notifications at the server all the time. One and
// not more: the answers to two could overtake each other, and an old value
// would stay as the last.
func (c *Client) publish() {
	var acks []*ua.SubscriptionAcknowledgement
	for {
		asked := c.subscriptions()
		if len(asked) == 0 {
			select {
			case <-c.added:
				continue
			case <-c.lost:
				return
			}
		}
		resp, err := send[*ua.PublishResponse](context.Background(), c, &ua.PublishRequest{SubscriptionAcknowledgements: acks})
		acks = nil
		if err != nil && !errors.Is(err, ua.StatusBadTimeout) {
			err = c.judge(context.Background(), err)
		}
		switch {
		case c.Err() != nil:
			return
		case errors.Is(err, ua.StatusBadTimeout):
			// Nobody answered: endSilent deals with the subscriptions.
		case err != nil:
			// It has none of these any more, or sent what cannot be read. The
			// ones made since are not concerned.
			for _, s := range asked {
				s.forget(err)
			}
		default:
			acks = c.notified(resp)
		}
	}
}

// notified hands out what a notification says, and gives back its receipt.
func (c *Client) notified(resp *ua.PublishResponse) []*ua.SubscriptionAcknowledgement {
	c.mu.Lock()
	s := c.subs[resp.SubscriptionID]
	if s != nil {
		s.heard = time.Now()
	}
	c.mu.Unlock()
	if s == nil || resp.NotificationMessage == nil || len(resp.NotificationMessage.NotificationData) == 0 {
		return nil // of a subscription just ended, or a sign of life
	}
	for _, data := range resp.NotificationMessage.NotificationData {
		if data == nil {
			continue
		}
		switch n := data.Value.(type) {
		case *ua.DataChangeNotification:
			for _, item := range n.MonitoredItems {
				c.mu.Lock()
				p, ok := s.points[item.ClientHandle]
				c.mu.Unlock()
				if ok {
					s.take(int(item.ClientHandle), p.value(item.Value))
				}
			}
		case *ua.StatusChangeNotification:
			s.forget(fmt.Errorf("the server ended the subscription: %w", statusError(codeOf(n.Status))))
			return nil
		}
	}
	return []*ua.SubscriptionAcknowledgement{{SubscriptionID: resp.SubscriptionID, SequenceNumber: resp.NotificationMessage.SequenceNumber}}
}
