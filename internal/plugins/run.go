package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
)

const maxOutput = 32 << 20

// Integration exposes a plugin as an integration type.
func (m *Manager) Integration(p *Plugin) integration.Integration {
	return &pluginIntegration{m: m, p: p}
}

type pluginIntegration struct {
	m *Manager
	p *Plugin
}

func (i *pluginIntegration) Info() integration.Info {
	man := i.p.Manifest
	return integration.Info{
		Type: man.ID, Name: man.Name, Description: model.Deref(man.Description),
		Kind: integration.KindPlugin, Fields: man.Fields, Changes: man.Changes, Backup: model.Deref(man.Backup),
	}
}

func (i *pluginIntegration) Apply(ctx context.Context, cfg integration.Config, change model.Change) ([]model.Device, error) {
	if !slices.Contains(i.p.Manifest.Changes, change.Kind) {
		return nil, fmt.Errorf("plugin %s cannot apply %s", i.p.Manifest.ID, change.Kind)
	}
	resp, err := i.m.runRequest(ctx, i.p, model.PluginActionApply, cfg, &change)
	if err != nil {
		return nil, err
	}
	return resp.Devices, nil
}

// Backup asks the plugin for its devices' configuration.
func (i *pluginIntegration) Backup(ctx context.Context, cfg integration.Config) ([]model.ConfigBackup, error) {
	if !model.Deref(i.p.Manifest.Backup) {
		return nil, fmt.Errorf("plugin %s keeps no configuration backups", i.p.Manifest.ID)
	}
	resp, err := i.m.run(ctx, i.p, model.PluginActionBackup, cfg)
	if err != nil {
		return nil, err
	}
	return resp.Backups, nil
}

// Timeout lets the collector give the plugin its own time limit.
func (i *pluginIntegration) Timeout() time.Duration { return timeout(i.p.Manifest) + 5*time.Second }

func (i *pluginIntegration) Collect(ctx context.Context, cfg integration.Config) ([]model.Device, error) {
	resp, err := i.m.run(ctx, i.p, model.PluginActionCollect, cfg)
	if err != nil {
		return nil, err
	}
	return resp.Devices, nil
}

func (i *pluginIntegration) Test(ctx context.Context, cfg integration.Config) (string, error) {
	resp, err := i.m.run(ctx, i.p, model.PluginActionTest, cfg)
	if err != nil {
		return "", err
	}
	return model.Deref(resp.Message), nil
}

// run executes the plugin once: request on stdin, response on stdout.
func (m *Manager) run(ctx context.Context, p *Plugin, action model.PluginAction, cfg integration.Config) (model.PluginResponse, error) {
	return m.runRequest(ctx, p, action, cfg, nil)
}

// runRequest is run with the change to apply (action apply).
func (m *Manager) runRequest(ctx context.Context, p *Plugin, action model.PluginAction, cfg integration.Config, change *model.Change) (model.PluginResponse, error) {
	var resp model.PluginResponse
	interpreter := m.Interpreter
	if interpreter == "" {
		if err := m.ensureEnv(ctx, p); err != nil {
			return resp, err
		}
		interpreter = p.python()
	}
	state := filepath.Join(p.home, "state", strconv.FormatInt(integration.Instance(ctx), 10))
	if err := os.MkdirAll(state, 0o700); err != nil {
		return resp, err
	}
	if err := os.MkdirAll(p.tmp(), 0o700); err != nil {
		return resp, err
	}
	req, err := json.Marshal(model.PluginRequest{
		Protocol: p.Manifest.Protocol, Action: action, Config: model.PluginRequestConfig(cfg), StateDir: &state, Change: change,
	})
	if err != nil {
		return resp, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout(p.Manifest))
	defer cancel()
	cmd := exec.CommandContext(ctx, interpreter, filepath.Join(p.root, p.Manifest.Entrypoint))
	cmd.Dir = p.root
	cmd.Env = append(childEnv(), "PYTHONUNBUFFERED=1", "PYTHONDONTWRITEBYTECODE=1", "TMPDIR="+p.tmp())
	if err := m.Sandbox.Wrap(cmd, m.runPolicy(p, interpreter, state)); err != nil {
		return resp, fmt.Errorf("plugin %s: %w", p.Manifest.ID, err)
	}
	cmd.Stdin = bytes.NewReader(req)
	var stdout limitedBuffer
	stdout.max = maxOutput
	var stderr limitedBuffer
	stderr.max = 64 << 10
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	runErr := cmd.Run()
	log := slog.With("plugin", p.Manifest.ID, "action", action, "duration", time.Since(start).Round(time.Millisecond))
	// What the plugin logged, free of credentials: kept in the run history
	// (and in the log at debug level).
	logged := masked(stderr.String(), p.Manifest.Fields, cfg)
	if logged != "" {
		log.Debug("plugin log", "stderr", tail(logged, 4000))
	}
	runLog := integration.RunLogFrom(ctx)
	runLog.Write(logged)
	if ctx.Err() != nil {
		runLog.Fail(integration.FailureTimeout)
		return resp, fmt.Errorf("plugin %s did not answer within %s", p.Manifest.ID, timeout(p.Manifest))
	}
	if stdout.overflow {
		runLog.Fail(integration.FailureTooLarge)
		return resp, fmt.Errorf("plugin %s answered more than %d MB", p.Manifest.ID, maxOutput>>20)
	}
	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 {
		runLog.Fail(integration.FailureCrashed)
		if runErr != nil {
			return resp, fmt.Errorf("plugin %s failed: %w: %s", p.Manifest.ID, runErr, tail(logged, 500))
		}
		return resp, errNoOutput
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		runLog.Fail(integration.FailureInvalidAnswer)
		log.Warn("plugin gave an invalid answer", "err", err, "stderr", tail(logged, 4000))
		return resp, fmt.Errorf("plugin %s gave an invalid answer: %w%s", p.Manifest.ID, err, excerpt(out, err, p.Manifest.Fields, cfg))
	}
	if resp.Error != nil {
		runLog.Fail(integration.FailureReported)
		return resp, errors.New(*resp.Error)
	}
	if runErr != nil {
		runLog.Fail(integration.FailureCrashed)
		return resp, fmt.Errorf("plugin %s failed: %w", p.Manifest.ID, runErr)
	}
	return resp, nil
}

// limitedBuffer keeps at most max bytes and remembers it overflowed.
type limitedBuffer struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.overflow = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

var _ io.Writer = (*limitedBuffer)(nil)
