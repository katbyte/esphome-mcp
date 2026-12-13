module github.com/katbyte/esphome-mcp

go 1.27.0

require (
	github.com/coder/websocket v1.8.16
	github.com/flynn/noise v1.1.0
	github.com/gookit/color v1.6.3
	github.com/katbyte/go-kt v0.9.2
	github.com/katbyte/home-assistant-mcp v0.1.1
	github.com/katbyte/pandorest v0.14.1
	github.com/sirupsen/logrus v1.10.2
	github.com/spf13/cobra v1.10.2
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/spf13/pflag v1.0.10 // indirect
	github.com/xo/terminfo v0.0.0-20220910002029-abceb7e1c41e // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/katbyte/home-assistant-mcp => ../home-assistant-mcp

replace github.com/katbyte/pandorest => ../../pandorest
