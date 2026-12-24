package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/clog"
	"github.com/spf13/viper"
)

// TestDashesToUnderscores proves a config file may spell a setting with dashes, as the flag is (ha-server), and have it read: the reader takes
// only underscores in a name and would skip the whole file over one dash. Values, comments and blank lines are left as they are.
func TestDashesToUnderscores(t *testing.T) {
	t.Parallel()

	in := "# a comment with a - dash\nha-server=http://host:6052\nenable-write=true\nundo-dir=/tmp/a-b\n\nHA_TOKEN=keep_me\n"
	want := "# a comment with a - dash\nha_server=http://host:6052\nenable_write=true\nundo_dir=/tmp/a-b\n\nHA_TOKEN=keep_me\n"
	if got := string(dashesToUnderscores([]byte(in))); got != want {
		t.Errorf("dashesToUnderscores\n got %q\nwant %q", got, want)
	}
}

// A line the config file's reader cannot read is said to be wrong without being repeated: it may be the one holding a token or a key.
func TestABadConfigLineIsNotRepeated(t *testing.T) {
	const key = "Q_CFNjTuj7aj-not-a-real-token"

	var logged bytes.Buffer
	was := clog.Log.Out
	clog.Log.SetOutput(&logged)
	t.Cleanup(func() { clog.Log.SetOutput(was) })

	viper.Reset()
	t.Cleanup(viper.Reset)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(filepath.Join(home, configName), []byte("auth token="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	readConfigFiles()

	if said := logged.String(); !strings.Contains(said, filepath.Join(home, configName)) || !strings.Contains(said, "each line is NAME=value") || strings.Contains(said, key) {
		t.Errorf("logged %q", said)
	}
}
