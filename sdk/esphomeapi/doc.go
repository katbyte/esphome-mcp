// Package esphomeapi talks to an ESPHome device directly, over the API Home Assistant uses, written from ESPHome's own api.proto at the pinned
// release. A device that encrypts is asked with its key, which the dashboard reads from the device's config; the key is never part of an error.
//
//	c, _ := esphomeapi.Dial(ctx, "desk.local", esphomeapi.Key(key))
//	defer c.Close()
//	info, _ := c.DeviceInfo(ctx)
//
// Only reads are here: what the device is, its entities, their states and its log.
package esphomeapi
