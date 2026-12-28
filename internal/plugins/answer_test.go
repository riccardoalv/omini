package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
