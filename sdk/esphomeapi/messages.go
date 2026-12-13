package esphomeapi

import (
	"fmt"

	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// byID and idOf are every message of the protocol by the number it is sent as, the id option api.proto gives it, and the other way round.
var byID, idOf = messages()

func messages() (ids map[uint32]protoreflect.MessageType, names map[protoreflect.FullName]uint32) {
	ids, names = map[uint32]protoreflect.MessageType{}, map[protoreflect.FullName]uint32{}

	all := pb.File_api_proto.Messages()
	for i := range all.Len() {
		desc := all.Get(i)
		id, ok := proto.GetExtension(desc.Options(), pb.E_Id).(uint32)
		if !ok || id == 0 {
			continue
		}

		kind, err := protoregistry.GlobalTypes.FindMessageByName(desc.FullName())
		if err != nil {
			panic(fmt.Sprintf("api.proto: %s is not registered: %v", desc.FullName(), err))
		}
		ids[id], names[desc.FullName()] = kind, id
	}

	return ids, names
}

// encode is a message as the type it is sent as and its body.
func encode(m proto.Message) (id uint32, body []byte, err error) {
	name := m.ProtoReflect().Descriptor().FullName()
	id, ok := idOf[name]
	if !ok {
		return 0, nil, fmt.Errorf("%s is not a message the protocol sends", name)
	}
	body, err = proto.Marshal(m)

	return id, body, err
}

// decode is the message a type and body are, or nil for a type this client does not know, which a newer device may send.
func decode(kind uint32, body []byte) (proto.Message, error) {
	t, ok := byID[kind]
	if !ok {
		return nil, nil
	}

	m := t.New().Interface()
	if err := proto.Unmarshal(body, m); err != nil {
		return nil, fmt.Errorf("a %s from the device did not decode: %w", t.Descriptor().Name(), err)
	}

	return m, nil
}
