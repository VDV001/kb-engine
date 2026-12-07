package phonepage

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestShellVersionChangesWithSameLengthAsset(t *testing.T) {
	files := fstest.MapFS{
		"app.js": {Data: []byte("const enabled = 0;")},
		"sw.js":  {Data: []byte("const version = '__DVK_SHELL_VERSION__';")},
	}
	before, _, err := versionedWorker(files)
	if err != nil {
		t.Fatal(err)
	}
	files["app.js"].Data = []byte("const enabled = 1;")
	after, worker, err := versionedWorker(files)
	if err != nil {
		t.Fatal(err)
	}
	if before == after || !strings.Contains(worker, after) {
		t.Fatal("replacing an asset with different bytes of the same length must version the worker")
	}
}
