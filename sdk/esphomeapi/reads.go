package esphomeapi

import (
	"context"
	"errors"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"google.golang.org/protobuf/proto"
)

// DeviceInfo is what the device says of itself: its name, MAC address, ESPHome version, when it was built, its board and what it can do.
func (c *Client) DeviceInfo(ctx context.Context) (*pb.DeviceInfoResponse, error) {
	var got *pb.DeviceInfoResponse
	err := c.exchange(ctx, &pb.DeviceInfoRequest{}, func(m proto.Message) (bool, error) {
		if info, ok := m.(*pb.DeviceInfoResponse); ok {
			got = info

			return true, nil
		}

		return false, nil
	})

	return got, err
}

// Entities are the device's entities, each a ListEntities…Response of its kind: sensors, switches, lights and the rest, with their names,
// object ids and keys.
func (c *Client) Entities(ctx context.Context) ([]proto.Message, error) {
	var got []proto.Message
	err := c.exchange(ctx, &pb.ListEntitiesRequest{}, func(m proto.Message) (bool, error) {
		if _, done := m.(*pb.ListEntitiesDoneResponse); done {
			return true, nil
		}
		got = append(got, m)

		return false, nil
	})

	return got, err
}

// StatesQuiet is how long States waits after the last state before it takes the device to have sent them all.
const StatesQuiet = 750 * time.Millisecond

// States is the state of each of the device's entities that has one, each a …StateResponse of its kind. A device sends them all when asked, and
// says nothing of when it is done, so they are taken as all once it has been quiet for StatesQuiet. It keeps sending changes after; the
// connection drops them.
func (c *Client) States(ctx context.Context) ([]proto.Message, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	quiet := errors.New("the device went quiet")
	timer := time.AfterFunc(StatesQuiet, func() { cancel(quiet) })
	defer timer.Stop()

	var got []proto.Message
	err := c.exchange(ctx, &pb.SubscribeStatesRequest{}, func(m proto.Message) (bool, error) {
		if isState(m) {
			got = append(got, m)
			timer.Reset(StatesQuiet)
		}

		return false, nil
	})
	if errors.Is(context.Cause(ctx), quiet) {
		err = nil
	}

	return got, err
}

// isState reports whether a message is an entity's state: every one has a key that names the entity and ends in StateResponse.
func isState(m proto.Message) bool {
	d := m.ProtoReflect().Descriptor()
	name := string(d.Name())

	return len(name) > len("StateResponse") && name[len(name)-len("StateResponse"):] == "StateResponse" && d.Fields().ByName("key") != nil
}

// Logs hands each line the device logs at level or above to onLine, in order, until ctx ends or onLine answers an error, which Logs answers.
// With dumpConfig the device first logs how it is set up. A device keeps sending lines after; the connection drops them.
func (c *Client) Logs(ctx context.Context, level pb.LogLevel, dumpConfig bool, onLine func(*pb.SubscribeLogsResponse) error) error {
	return c.exchange(ctx, &pb.SubscribeLogsRequest{Level: level, DumpConfig: dumpConfig}, func(m proto.Message) (bool, error) {
		line, ok := m.(*pb.SubscribeLogsResponse)
		if !ok {
			return false, nil
		}

		return false, onLine(line)
	})
}
