package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
)

// TestAnInvalidAnswerShowsWhereItBroke: the error quotes the answer around
// where it stopped being JSON, with the integration's secret masked.
func TestAnInvalidAnswerShowsWhereItBroke(t *testing.T) {
	dev := t.TempDir()
	_ = os.WriteFile(filepath.Join(dev, "plugin.yaml"), []byte(`id: odd
name: Odd
version: 1.0.0
protocol: 1
entrypoint: main.sh
timeout_s: 5
fields:
  - {key: host, type: host, required: true}
  - {key: token, type: secret}
`), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "main.sh"), []byte(`cat > /dev/null
echo 'using token s3cr3t-t0ken' >&2
echo '{"devices":[{"key":"ap","name":"ap s3cr3t-t0ken","radios":[{"band":"5","tx_power_dbm":NaN}]}]}'
`), 0o644)
	m := &Manager{Dir: t.TempDir(), DevDirs: []string{dev}, Interpreter: "/bin/sh"}
	list, errs := m.Load()
	if len(errs) != 0 || len(list) != 1 {
		t.Fatalf("load: %v", errs)
	}
	_, err := m.Integration(list[0]).Collect(context.Background(), integration.Config{"host": "x", "token": "s3cr3t-t0ken"})
	if err == nil {
		t.Fatal("an answer with NaN must fail")
	}
	msg := err.Error()
	for _, want := range []string{"plugin odd gave an invalid answer", "invalid character 'N'", `"tx_power_dbm":NaN`, "ap ***"} {
		if !strings.Contains(msg, want) {
			t.Errorf("%q is missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "s3cr3t") {
		t.Errorf("the secret leaked: %q", msg)
	}
}

func TestExcerptNeverCutsASecretInHalf(t *testing.T) {
	fields := []model.FormField{{Key: "token", Type: model.FormFieldTypeSecret}}
	cfg := integration.Config{"token": strings.Repeat("k", 100)}
	out := []byte(`{"name":"` + strings.Repeat("k", 100) + `",x}`)
	err := jsonErr(out)
	got := excerpt(out, err, fields, cfg)
	if strings.Contains(got, "k") {
		t.Errorf("part of the secret leaked: %q", got)
	}
	if !strings.Contains(got, `"name":"***",x}`) {
		t.Errorf("excerpt: %q", got)
	}
}

func jsonErr(out []byte) error {
	var v any
	return json.Unmarshal(out, &v)
}

// TestARunRecordsWhatThePluginLogged: the run log gets the plugin's stderr
// with its secrets masked, and the kind of failure that ended the run.
func TestARunRecordsWhatThePluginLogged(t *testing.T) {
	dev := t.TempDir()
	_ = os.WriteFile(filepath.Join(dev, "plugin.yaml"), []byte(`id: chatty
name: Chatty
version: 1.0.0
protocol: 1
entrypoint: main.sh
timeout_s: 5
fields:
  - {key: host, type: host, required: true}
  - {key: token, type: secret}
`), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "main.sh"), []byte(`cat > /dev/null
echo "INFO omini.plugin: logging in with s3cr3t-t0ken" >&2
case "$(cat "$0.mode")" in
  error) echo '{"error":"invalid API key"}'; exit 1 ;;
  slow) exec sleep 5 ;;
  *) echo '{"devices":[]}' ;;
esac
`), 0o644)
	m := &Manager{Dir: t.TempDir(), DevDirs: []string{dev}, Interpreter: "/bin/sh"}
	list, errs := m.Load()
	if len(errs) != 0 || len(list) != 1 {
		t.Fatalf("load: %v", errs)
	}
	cfg := integration.Config{"host": "x", "token": "s3cr3t-t0ken"}
	for _, c := range []struct {
		mode string
		want integration.Failure
	}{{"ok", ""}, {"error", integration.FailureReported}, {"slow", integration.FailureTimeout}} {
		_ = os.WriteFile(filepath.Join(dev, "main.sh.mode"), []byte(c.mode), 0o644)
		l := &integration.RunLog{}
		ctx, cancel := context.WithTimeout(integration.WithRunLog(context.Background(), l), 2*time.Second)
		_, _ = m.Integration(list[0]).Collect(ctx, cfg)
		cancel()
		if l.Failure() != c.want {
			t.Errorf("%s: failure = %q, want %q", c.mode, l.Failure(), c.want)
		}
		if got := l.String(); !strings.Contains(got, "logging in with ***") || strings.Contains(got, "s3cr3t") {
			t.Errorf("%s: log = %q", c.mode, got)
		}
	}
}
