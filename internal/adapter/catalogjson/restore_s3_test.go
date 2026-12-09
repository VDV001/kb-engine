package catalogjson_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	json "encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/usecase/query"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

const (
	recoveryBucket = "kbengine-catalog"
	recoveryOld    = `{"entries":[
		{"id":41,"title":"Synthetic archive entry","url":"https://example.invalid/archive","category":"golang","status":"keep","lifecycle":"active"},
		{"id":42,"title":"Synthetic archive companion","url":"https://example.invalid/companion","category":"golang","status":"keep","lifecycle":"active"}
	]}`
	recoveryLatest = `{"entries":[
		{"id":41,"title":"Synthetic replacement entry","url":"https://example.invalid/latest","category":"golang","status":"keep","lifecycle":"active"}
	]}`
)

type recoveryObject struct {
	VersionID    string    `json:"VersionId"`
	LastModified time.Time `json:"LastModified"`
}

func TestRestoreCatalogS3Version(t *testing.T) {
	if os.Getenv("KBENGINE_LOCALSTACK_RESTORE") != "1" {
		t.Skip("requires the versioned LocalStack bucket from deploy/terraform")
	}
	dir := t.TempDir()
	expected := recoveryFixture(t, dir, "old.json", recoveryOld)
	latest := recoveryFixture(t, dir, "latest.json", recoveryLatest)

	// A unique prefix in the disposable test bucket isolates repeat runs.
	prefix := "restore-check/" + strings.ToLower(rand.Text())
	source, restored := prefix+"/source.json", prefix+"/restored.json"
	selected := putRecoveryObject(t, source, expected)
	current := putRecoveryObject(t, source, latest)
	if selected == current {
		t.Fatal("the two writes returned the same version ID")
	}

	started := time.Now()
	download := filepath.Join(dir, "selected.json")
	version := getRecoveryObject(t, source, selected, download)
	oldSHA := sha256.Sum256([]byte(recoveryOld))
	if version.VersionID != selected || version.LastModified.IsZero() || recoverySHA(t, download) != oldSHA {
		t.Fatalf("selected version did not return the expected bytes and metadata: %+v", version)
	}

	restoredID := putRecoveryObject(t, restored, download)
	recovered := filepath.Join(dir, "restored.json")
	got := getRecoveryObject(t, restored, "", recovered)
	if got.VersionID != restoredID {
		t.Fatalf("restored object version = %q, want %q", got.VersionID, restoredID)
	}
	count, err := inspectRecovery(recovered, recoveryCatalog{
		sha: oldSHA, count: 2, title: "Synthetic archive entry",
	})
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(started)

	checkUnknownRecoveryVersion(t, source, dir)
	unchanged := filepath.Join(dir, "source-after.json")
	after := getRecoveryObject(t, source, "", unchanged)
	if after.VersionID != current {
		t.Fatal("restoration changed the current source version")
	}
	if _, err := inspectRecovery(unchanged, recoveryCatalog{
		sha: sha256.Sum256([]byte(recoveryLatest)), count: 1, title: "Synthetic replacement entry",
	}); err != nil {
		t.Fatalf("current source catalog: %v", err)
	}

	t.Logf("catalog recovery: bucket=%s source=%s restored=%s", recoveryBucket, source, restored)
	t.Logf("selected_version=%s selected_last_modified=%s restored_sha256=%x entries=%d search_id=41 elapsed_to_verified_read_ms=%d",
		selected, version.LastModified.UTC().Format(time.RFC3339Nano), oldSHA, count, elapsed.Milliseconds())
	t.Log("controls: unknown version refused with NoSuchVersion; source version and SHA-256 unchanged")
}

func TestInspectCatalogRecoveryRejectsCurrentVersion(t *testing.T) {
	dir := t.TempDir()
	expected := recoveryFixture(t, dir, "old.json", recoveryOld)
	latest := recoveryFixture(t, dir, "latest.json", recoveryLatest)
	want := recoveryCatalog{sha: sha256.Sum256([]byte(recoveryOld)), count: 2, title: "Synthetic archive entry"}
	if count, err := inspectRecovery(expected, want); err != nil || count != 2 {
		t.Fatalf("old fixture: count=%d, err=%v", count, err)
	}
	if _, err := inspectRecovery(latest, want); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("valid latest fixture must fail the digest check, got %v", err)
	}
	current := recoveryCatalog{sha: sha256.Sum256([]byte(recoveryLatest)), count: 1, title: "Synthetic replacement entry"}
	if count, err := inspectRecovery(latest, current); err != nil || count != 1 {
		t.Fatalf("latest fixture: count=%d, err=%v", count, err)
	}
	unreadable := strings.Replace(recoveryLatest, `"status":"keep"`, `"status":"invalid"`, 1)
	bad := recoveryFixture(t, dir, "unreadable.json", unreadable)
	current.sha = sha256.Sum256([]byte(unreadable))
	if _, err := inspectRecovery(bad, current); err == nil || !strings.Contains(err.Error(), "unreadable=1") {
		t.Fatalf("matching bytes must still be readable by KB, got %v", err)
	}
}

type recoveryCatalog struct {
	sha   [sha256.Size]byte
	count int
	title string
}

func inspectRecovery(path string, expected recoveryCatalog) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if actual := sha256.Sum256(data); actual != expected.sha {
		return 0, fmt.Errorf("restored SHA-256 = %x, want %x", actual, expected.sha)
	}
	svc := query.NewService(catalogjson.FileLoader{Path: path})
	stats, err := svc.Stats()
	if err != nil {
		return 0, err
	}
	if stats.Total != expected.count || len(stats.Unreadable) != 0 {
		return 0, fmt.Errorf("KB stats: total=%d, unreadable=%d, want %d and 0", stats.Total, len(stats.Unreadable), expected.count)
	}
	entries, err := svc.Entries()
	if err != nil {
		return 0, err
	}
	hits := search.Filter(entries, "#41")
	if len(hits) != 1 || hits[0].ID() != 41 || hits[0].Title() != expected.title {
		return 0, fmt.Errorf("KB search did not find entry #41 with title %q", expected.title)
	}
	return stats.Total, nil
}

func recoveryFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func recoverySHA(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func putRecoveryObject(t *testing.T, key, path string) string {
	t.Helper()
	meta := recoveryAWS(t, "put-object", "--bucket", recoveryBucket, "--key", key, "--body", path)
	if meta.VersionID == "" || meta.VersionID == "null" {
		t.Fatalf("no version ID for %s: is bucket versioning enabled?", key)
	}
	return meta.VersionID
}

func getRecoveryObject(t *testing.T, key, version, path string) recoveryObject {
	t.Helper()
	args := []string{"get-object", "--bucket", recoveryBucket, "--key", key}
	if version != "" {
		args = append(args, "--version-id", version)
	}
	return recoveryAWS(t, append(args, path)...)
}

func checkUnknownRecoveryVersion(t *testing.T, key, dir string) {
	t.Helper()
	_, err := runRecoveryAWS(t, "get-object", "--bucket", recoveryBucket, "--key", key,
		"--version-id", "00000000-0000-4000-8000-000000000000", filepath.Join(dir, "unknown.json"))
	if err == nil || !strings.Contains(err.Error(), "(NoSuchVersion)") {
		t.Fatalf("unknown version: want NoSuchVersion, got %v", err)
	}
}

func recoveryAWS(t *testing.T, args ...string) recoveryObject {
	t.Helper()
	raw, err := runRecoveryAWS(t, args...)
	if err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}
	var result recoveryObject
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("%s metadata: %v", args[0], err)
	}
	return result
}

func runRecoveryAWS(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Only the disposable LocalStack fixture is a valid target for this test.
	options := []string{"--endpoint-url=http://127.0.0.1:4566", "--region=eu-central-1", "--output=json", "--no-cli-pager", "s3api"}
	cmd := exec.CommandContext(ctx, "aws", append(options, args...)...)
	cmd.Env = append(os.Environ(),
		"AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_SESSION_TOKEN=", "AWS_EC2_METADATA_DISABLED=true",
		"AWS_CONFIG_FILE="+os.DevNull, "AWS_SHARED_CREDENTIALS_FILE="+os.DevNull, "NO_PROXY=127.0.0.1")
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(diagnostics.String()))
	}
	return out, nil
}
