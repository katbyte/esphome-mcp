// Package devicebuilderws is the connection to an ESPHome dashboard (Device Builder) that the generated client in sdk/devicebuilder calls through:
// one websocket, signed in, with every call numbered and its result matched back to it, streams handed over event by event, and a lock that
// refuses changes when the connection only reads.
//
//	conn, _ := devicebuilderws.New("http://esphome.local:6052", devicebuilderws.Password(user, pass))
//	db, _ := devicebuilderclient.New(conn)
//	devices, err := db.Devices.List(ctx)
package devicebuilderws
