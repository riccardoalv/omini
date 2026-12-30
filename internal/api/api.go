// Package api exposes Omini's HTTP API and serves the web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/appicons"
	"github.com/riccardoalv/omini/internal/auth"
	"github.com/riccardoalv/omini/internal/collector"
	"github.com/riccardoalv/omini/internal/flows"
	"github.com/riccardoalv/omini/internal/geoip"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/logbuf"
	"github.com/riccardoalv/omini/internal/netscan"
	"github.com/riccardoalv/omini/internal/plugins"
	"github.com/riccardoalv/omini/internal/secret"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/webui"
)

const sessionCookie = "omini_session"

// CSRFHeader must be sent with every state-changing request. Browsers do not
// let other sites set custom headers without CORS, which Omini never allows.
const CSRFHeader = "X-Omini-Request"

// WebFinder detects web interfaces on an IP (*webui.Prober in production).
type WebFinder interface {
	Find(ctx context.Context, ip string) ([]webui.Service, error)
}

type Server struct {
	Store     *store.Store
	Registry  *integration.Registry
	Box       *secret.Box
	Collector *collector.Collector
	Auth      *auth.Service
	WebUI     WebFinder
	Plugins   *plugins.Manager
	// PluginIndex keeps the store's remote index fresh (nil: shipped list only).
	PluginIndex *plugins.Index
	Icons       http.Handler // app icons (internal/appicons); public, used by <img>
	UI          fs.FS        // built web UI; nil serves a placeholder page
	// Flows receives NetFlow/IPFIX/sFlow (nil: no flow data).
	Flows *flows.Service
	// Geo tells where internet addresses are (nil: no places).
	Geo *geoip.DB
	// NotifyClient sends test notifications (nil: a default client).
	NotifyClient *http.Client
	// Capabilities: what the network scan can do where Omini runs.
	Capabilities netscan.Capabilities
	// Logs is Omini's recent log, for the log screen (nil: none).
	Logs    *logbuf.Buffer
	Version string
}

// Handler returns the HTTP handler with all routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints.
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.HandleFunc("POST /api/auth/setup", s.authSetup)
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/logout", s.authLogout)
	if s.Icons != nil {
		mux.Handle("GET /api/icons/{name}", s.Icons)
		mux.HandleFunc("GET /api/icons", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=86400")
			writeJSON(w, http.StatusOK, appicons.Names())
		})
	}

	// Authenticated endpoints.
	private := http.NewServeMux()
	private.HandleFunc("PATCH /api/me", s.updateMe)
	private.HandleFunc("POST /api/me/password", s.changePassword)
	private.HandleFunc("GET /api/integration-types", s.integrationTypes)
	private.HandleFunc("GET /api/integrations", s.listIntegrations)
	private.HandleFunc("POST /api/integrations", s.createIntegration)
	private.HandleFunc("PUT /api/integrations/{id}", s.updateIntegration)
	private.HandleFunc("DELETE /api/integrations/{id}", s.deleteIntegration)
	private.HandleFunc("POST /api/integrations/test", s.testIntegration)
	private.HandleFunc("GET /api/collection", s.getCollection)
	private.HandleFunc("GET /api/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"capabilities": s.Capabilities, "limited": s.Capabilities.Limited()})
	})
	private.HandleFunc("PUT /api/collection", s.setCollection)
	private.HandleFunc("POST /api/collection/run", s.runRound)
	private.HandleFunc("POST /api/integrations/{id}/run", s.runIntegration)
	private.HandleFunc("GET /api/integrations/{id}/runs", s.integrationRuns)
	private.HandleFunc("POST /api/integrations/{id}/move", s.moveIntegration)
	private.HandleFunc("GET /api/topology", s.topology)
	private.HandleFunc("POST /api/refresh", s.refresh)
	private.HandleFunc("GET /api/inventory", s.listInventory)
	private.HandleFunc("PATCH /api/inventory/{id}", s.updateInventory)
	private.HandleFunc("POST /api/inventory/delete", s.deleteInventory)
	private.HandleFunc("GET /api/people", s.listPeople)
	private.HandleFunc("POST /api/people", s.createPerson)
	private.HandleFunc("PATCH /api/people/{id}", s.updatePerson)
	private.HandleFunc("DELETE /api/people/{id}", s.deletePerson)
	private.HandleFunc("POST /api/people/{id}/pause", s.pausePerson)
	private.HandleFunc("POST /api/people/{id}/resume", s.resumePerson)
	private.HandleFunc("GET /api/plugins", s.listPlugins)
	private.HandleFunc("GET /api/plugins/catalog", s.pluginCatalog)
	private.HandleFunc("GET /api/plugins/index", s.pluginIndex)
	private.HandleFunc("GET /api/plugins/sandbox", s.pluginSandbox)
	private.HandleFunc("POST /api/plugins/index/refresh", s.refreshPluginIndex)
	private.HandleFunc("GET /api/plugins/updates", s.pluginUpdates)
	private.HandleFunc("POST /api/plugins/update-all", s.updateAllPlugins)
	private.HandleFunc("POST /api/plugins", s.installPlugin)
	private.HandleFunc("DELETE /api/plugins/{id}", s.removePlugin)
	private.HandleFunc("PUT /api/layout", s.saveLayout)
	private.HandleFunc("DELETE /api/layout", s.resetLayout)
	private.HandleFunc("POST /api/areas", s.createArea)
	private.HandleFunc("PATCH /api/areas/{id}", s.updateArea)
	private.HandleFunc("DELETE /api/areas/{id}", s.deleteArea)
	private.HandleFunc("GET /api/nodes/{id}/web", s.nodeWeb)
	private.HandleFunc("POST /api/nodes/{id}/scan", s.scanNode)
	private.HandleFunc("PUT /api/nodes/{id}/ports/{port}", s.setPortLabel)
	private.HandleFunc("POST /api/nodes/{id}/changes", s.applyChange)
	private.HandleFunc("GET /api/nodes/{id}/changes", s.configChanges)
	private.HandleFunc("GET /api/change-settings", s.changeSettings)
	private.HandleFunc("PUT /api/change-settings", s.setChangeSettings)
	private.HandleFunc("GET /api/alert-thresholds", s.alertThresholds)
	private.HandleFunc("PUT /api/alert-thresholds", s.setAlertThresholds)
	private.HandleFunc("GET /api/map-settings", s.mapSettings)
	private.HandleFunc("PUT /api/map-settings", s.setMapSettings)
	private.HandleFunc("GET /api/alerts", s.alerts)
	private.HandleFunc("POST /api/alerts/dismiss", s.dismissAlerts)
	private.HandleFunc("GET /api/mutes", s.mutes)
	private.HandleFunc("PUT /api/nodes/{id}/mute", s.muteNode)
	private.HandleFunc("DELETE /api/nodes/{id}/mute", s.unmuteNode)
	private.HandleFunc("POST /api/alerts/{id}/dismiss", s.dismissAlert)
	private.HandleFunc("GET /api/presence", s.presence)
	private.HandleFunc("GET /api/history", s.trafficHistory)
	private.HandleFunc("GET /api/flows", s.flowsView)
	private.HandleFunc("GET /api/internet", s.internetUsage)
	private.HandleFunc("GET /api/nodes/{id}/destinations", s.nodeDestinations)
	private.HandleFunc("GET /api/dns-dhcp", s.servicesView)
	private.HandleFunc("GET /api/vlans", s.listVlans)
	private.HandleFunc("POST /api/vlans", s.createVlan)
	private.HandleFunc("PATCH /api/vlans/{id}", s.updateVlan)
	private.HandleFunc("DELETE /api/vlans/{id}", s.deleteVlan)
	private.HandleFunc("POST /api/nodes/{id}/vlan-plan", s.planVlans)
	private.HandleFunc("PUT /api/nodes/{id}/reservation", s.reserve)
	private.HandleFunc("PUT /api/wifi", s.setWifi)
	private.HandleFunc("DELETE /api/wifi/{ssid}", s.deleteWifi)
	private.HandleFunc("GET /api/wifi/channels", s.planChannels)
	private.HandleFunc("POST /api/wifi/channels", s.applyChannels)
	private.HandleFunc("DELETE /api/nodes/{id}/reservation", s.unreserve)
	private.HandleFunc("GET /api/fix-ip", s.fixCandidates)
	private.HandleFunc("GET /api/nodes/{id}/dns-name", s.dnsName)
	private.HandleFunc("PUT /api/nodes/{id}/dns-name", s.setDNSName)
	private.HandleFunc("GET /api/nodes/{id}/actions", s.hostActions)
	private.HandleFunc("GET /api/nodes/{id}/backups", s.listBackups)
	private.HandleFunc("GET /api/backups/{id}", s.getBackup)
	private.HandleFunc("POST /api/integrations/{id}/backup", s.backupNow)
	private.HandleFunc("POST /api/nodes/{id}/wake", s.wake)
	private.HandleFunc("PUT /api/nodes/{id}/pause", s.pause)
	private.HandleFunc("DELETE /api/nodes/{id}/pause", s.resume)
	private.HandleFunc("POST /api/fix-ip", s.fixMany)
	private.HandleFunc("POST /api/nodes/{id}/vlans", s.applyVlans)
	private.HandleFunc("GET /api/diagnostics", s.diagnosticsBundle)
	private.HandleFunc("GET /api/logs", s.logs)
	private.HandleFunc("GET /api/notifier-types", s.notifierTypes)
	private.HandleFunc("GET /api/notifiers", s.listNotifiers)
	private.HandleFunc("POST /api/notifiers", s.createNotifier)
	private.HandleFunc("PUT /api/notifiers/{id}", s.updateNotifier)
	private.HandleFunc("DELETE /api/notifiers/{id}", s.deleteNotifier)
	private.HandleFunc("POST /api/notifiers/test", s.testNotifier)
	private.HandleFunc("GET /api/notifier-settings", s.notifierSettings)
	private.HandleFunc("PUT /api/notifier-settings", s.setNotifierSettings)
	private.HandleFunc("GET /api/tokens", s.listTokens)
	private.HandleFunc("POST /api/tokens", s.createToken)
	private.HandleFunc("DELETE /api/tokens/{id}", s.deleteToken)
	mux.Handle("/api/", s.requireAuth(private))

	// The MCP server: its tools only read (a token may post to it).
	mux.Handle("/mcp", s.mcpHandler())

	mux.Handle("/", s.ui())
	return s.csrf(mux)
}

// --- middleware ---

func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get(CSRFHeader) == "" {
				writeError(w, http.StatusForbidden, "missing "+CSRFHeader+" header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	return ""
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
	})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write response", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// internalError logs the real error and returns a generic message.
func internalError(w http.ResponseWriter, err error) {
	slog.Error("api error", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON body: %v", err))
		return false
	}
	return true
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version})
}

func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}
