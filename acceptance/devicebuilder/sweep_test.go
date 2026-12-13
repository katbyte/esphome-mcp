//go:build acceptance

package devicebuilder_test

import (
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/shapes"
	"github.com/katbyte/pandorest/sweep"
)

// loadService is the service sdk/devicebuilder was generated as, and the definitions it was generated from.
func loadService(t *testing.T) (svc config.Service, defs *definitions.Service) {
	t.Helper()

	svc, _ = config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("../..").Resolve()
	if err != nil {
		t.Fatal(err)
	}
	defs, err = definitions.Load(svc.Path(svc.Definitions))
	if err != nil {
		t.Fatal(err)
	}

	return svc, defs
}

// Every command that changes nothing is called against the dashboard, and each answers with something that lands in its type, or has a case that
// says why not.
func TestReadSweep(t *testing.T) {
	_, db := live(t)
	svc, defs := loadService(t)
	notes := &shapes.Notes{Rules: svc.AnswerRules}

	sweep.Sweep{
		Definitions: defs,
		Client:      *db,
		Cases:       sweepCases(t, db),
		// a read is answered at once; one that is not would otherwise hold the suite for minutes
		Timeout: 20 * time.Second,
		Notes:   notes,
	}.Run(t)

	// what was heard is kept beside the document, so the answers are typed from it when the client is next generated
	if err := notes.Save(svc.Path(svc.AnswersPath(svc.Version))); err != nil {
		t.Fatal(err)
	}
}
