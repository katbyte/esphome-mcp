// Package workarounds is what pandorest is told about Device Builder beyond the list of its commands: how the client is laid out and which
// commands change nothing. The generator and the live suites both read it.
package workarounds

import (
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/importer/workarounds"
)

// Service is the name the documents and the generated package go by.
const Service = "devicebuilder"

// Ungrouped is the group a command with no group in its name would be generated under. Device Builder has none today.
const Ungrouped = "core"

// Services is the one client generated here: every command the dashboard takes over its socket.
var Services = []config.Service{{
	Name:     Service,
	Package:  "devicebuilder",
	Output:   "sdk/devicebuilder",
	Document: config.JSONRPCDocument,
	Naming:   config.OperationIDNaming,
	// a command is named as the dashboard names it, devices/get_config, and sent as it is named
	MethodSeparator: "/",
	Ungrouped:       Ungrouped,
	// a package per group of commands, so devices/get_config is c.Devices.GetConfig
	Grouped:     true,
	TypedUnions: true,
	// a record the source writes twice, once with different spacing in its description, is one record
	IgnoreSpacing: true,
	ClientPackage: "devicebuilderclient",
	// a field a command needs is always sent, even when it is false or empty
	SendRequired: true,
	Notes:        "Every command goes over one socket. A device is named by its configuration, the YAML file's path under the config folder. Commands that stream (logs, validate, following a job) answer through the connection's Stream, not their generated method.",
	// Device Builder has no role that may only read, so the commands that change nothing are named (reads.go)
	Reads: reads,
	// most answers are a loose dictionary in the source, so each is typed from what a real dashboard was seen to answer (make testacc-sdk notes them)
	LearnAnswers: true,
	AnswerRules:  answerRules,
}}

// All are the fixes to the list of methods. None are needed yet.
var All = []workarounds.Workaround{}

// IsRead reports whether a command changes nothing, by its name as it is sent.
func IsRead(command string) bool {
	return readSet[command]
}

// readSet is reads as a set.
var readSet = func() map[string]bool {
	m := make(map[string]bool, len(reads))
	for _, r := range reads {
		m[r] = true
	}

	return m
}()

// Reads are the commands that change nothing, by name.
func Reads() []string {
	return reads
}
