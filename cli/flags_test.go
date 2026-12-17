package cli

import "testing"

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
