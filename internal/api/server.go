package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zaolin/framework-powerd/internal/config"
	"github.com/zaolin/framework-powerd/internal/fan"
	"github.com/zaolin/framework-powerd/internal/gpu"
	"github.com/zaolin/framework-powerd/internal/led"
	"github.com/zaolin/framework-powerd/internal/llm"
	"github.com/zaolin/framework-powerd/internal/netaudit"
	"github.com/zaolin/framework-powerd/internal/npu"
	"github.com/zaolin/framework-powerd/internal/nvme"
	"github.com/zaolin/framework-powerd/internal/power"
	"github.com/zaolin/framework-powerd/internal/smartd"
	"github.com/zaolin/framework-powerd/internal/sysinfo"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/time/rate"
)

// maxRequestBody limits JSON body size to prevent memory exhaustion (S4).
const maxRequestBody = 1 << 20 // 1 MiB

// rateBucket tracks a per-client limiter plus when it was last seen so stale
// buckets can be pruned from memory.
type rateBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// StatusResponse represents the system status
type StatusResponse struct {
	Mode             string                      `json:"mode"`
	TunableMode      string                      `json:"tunable_mode"`
	IsIdle           bool                        `json:"is_idle"`
	SecondsUntilIdle float64                     `json:"seconds_until_idle"`
	IsGameRunning    bool                        `json:"is_game_running"`
	IsGamePaused     bool                        `json:"is_game_paused"`
	IsRemotePlay     bool                        `json:"is_remote_play"`
	GamePID          int                         `json:"game_pid"`
	Uptime           string                      `json:"uptime"`
	UptimeSeconds    float64                     `json:"uptime_seconds"`
	Power            power.PowerStatus           `json:"power"`
	Memory           sysinfo.MemoryInfo          `json:"memory"`
	NetworkDevices   []power.NetworkDeviceStatus `json:"network_devices"`
	Smartd           *smartd.Stats               `json:"smartd,omitempty"`
	NVMe             *nvme.Stats                 `json:"nvme,omitempty"`
	LLM              *llm.Stats                  `json:"llm,omitempty"`
	GPU              *gpu.Stats                  `json:"gpu,omitempty"`
	NPU              *npu.Stats                  `json:"npu,omitempty"`
	Fan              *fan.Stats                  `json:"fan,omitempty"`
	Network          *netaudit.Stats             `json:"network,omitempty"`
	LED              *led.Stats                  `json:"led,omitempty"`
	Config           *config.Config              `json:"config,omitempty"`
	RestartRequired  bool                        `json:"restart_required"`
	SystemInfo       sysinfo.SystemInfo          `json:"system_info"`
	Health           HealthResponse              `json:"health"`
}

// MonitorHealth summarizes the state of the optional background monitors.
type MonitorHealth struct {
	Turbostat string `json:"turbostat"` // ok | stale | waiting
	Smartd    bool   `json:"smartd"`
	NVMe      string `json:"nvme"` // disabled | ok | warning | critical
	LLM       string `json:"llm"`  // disabled | ok | waiting | error
	NPU       string `json:"npu"`  // disabled | absent | ok | waiting | error
	Fan       string `json:"fan"`  // disabled | unsupported | waiting | auto | curve | error
	GPU       bool   `json:"gpu"`
	GPUFCLK   string `json:"gpu_fclk"` // disabled | unsupported | waiting | auto | highest | fixed | error
	Network   string `json:"network"`  // disabled | waiting | ok | error
	LED       string `json:"led"`      // disabled | unsupported | waiting | ok | error
}

// GPUMonitor is the GPU telemetry and FCLK control surface used by the API.
type GPUMonitor interface {
	GetStats() gpu.Stats
	SetFCLKMode(mode string, index *int) error
	FCLKSelection() (string, *int)
	FCLKRetrying() bool
	FCLKHealth() string
}

// HealthResponse is the unauthenticated /healthz payload.
type HealthResponse struct {
	Status                string                  `json:"status"` // ok | degraded
	Version               string                  `json:"version"`
	UptimeSeconds         float64                 `json:"uptime_seconds"`
	IsIdle                bool                    `json:"is_idle"`
	PowerSampleAgeSeconds float64                 `json:"power_sample_age_seconds"`
	MemoryUsedPercent     float64                 `json:"memory_used_percent"`
	Monitors              MonitorHealth           `json:"monitors"`
	MetricsState          power.PersistenceStatus `json:"metrics_state"`
}

// Server handles API requests
type Server struct {
	pm             *power.PowerManager
	powerMonitor   *power.PowerMonitor
	smartdMonitor  *smartd.Monitor
	nvmeMonitor    *nvme.Monitor
	llmMonitor     *llm.Monitor
	gpuMonitor     GPUMonitor
	npuMonitor     *npu.Monitor
	fanMonitor     *fan.Monitor
	networkMonitor *netaudit.Monitor
	ledController  *led.Controller
	configStore    *config.Store
	restart        func()
	restartOnce    sync.Once
	jwtSecret      []byte
	sysInfo        sysinfo.SystemInfo
	startedAt      time.Time

	// rateLimiter per-client token bucket for /mode and /activity (S9).
	rateMu      sync.Mutex
	rateBuckets map[string]*rateBucket
}

// NewServer creates a new API server
func NewServer(pm *power.PowerManager, monitor *power.PowerMonitor, jwtSecret string, smartdMon *smartd.Monitor, nvmeMon *nvme.Monitor, llmMon *llm.Monitor, npuMon *npu.Monitor, fanMon *fan.Monitor, gpuMon GPUMonitor, sysInfo sysinfo.SystemInfo, networkMon *netaudit.Monitor, ledController *led.Controller) *Server {
	return &Server{
		pm:             pm,
		powerMonitor:   monitor,
		smartdMonitor:  smartdMon,
		nvmeMonitor:    nvmeMon,
		llmMonitor:     llmMon,
		gpuMonitor:     gpuMon,
		npuMonitor:     npuMon,
		fanMonitor:     fanMon,
		networkMonitor: networkMon,
		ledController:  ledController,
		jwtSecret:      []byte(jwtSecret),
		sysInfo:        sysInfo,
		startedAt:      time.Now(),
		rateBuckets:    make(map[string]*rateBucket),
	}
}

// SetConfigStore attaches the writable configuration store.
func (s *Server) SetConfigStore(store *config.Store) {
	s.configStore = store
}

// SetRestartFunc registers the daemon restart callback.
func (s *Server) SetRestartFunc(restart func()) {
	s.restart = restart
}

// writeJSON centralizes JSON responses and prevents caching of live state.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writeJSON: encode failed: %v", err)
	}
}

// jwtClaims is the typed claims struct enforced by ParseWithClaims (S6).
type jwtClaims struct {
	Authorized bool `json:"authorized"`
	jwt.RegisteredClaims
}

// AuthMiddleware validates a JWT Bearer token with strict claim enforcement (S6, S7).
func (s *Server) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(s.jwtSecret) == 0 {
			next(w, r)
			return
		}

		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// S7: Enforce Bearer scheme — reject non-Bearer headers explicitly.
		if !strings.HasPrefix(authHeader, "Bearer ") {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		tokenString := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))

		// S6: ParseWithClaims with a typed claims struct. jwt/v5 validates
		// exp/nbf/iat automatically via RegisteredClaims; we additionally
		// require the "authorized" claim to be true.
		claims := &jwtClaims{}
		token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return s.jwtSecret, nil
		})

		if err != nil || !token.Valid {
			// S12+S17: Log the real error server-side; return generic message.
			if err != nil {
				log.Printf("Auth error: %v", err)
			}
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// S6: Enforce the "authorized" claim.
		if !claims.Authorized {
			log.Println("Auth error: token missing 'authorized' claim")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		next(w, r)
	}
}

// RateLimit returns a per-client rate limiter middleware (S9). Allows 1
// request/sec with a burst of 5.
func (s *Server) RateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		clientIP := clientHost(r.RemoteAddr)
		now := time.Now()

		s.rateMu.Lock()
		bucket, ok := s.rateBuckets[clientIP]
		if !ok {
			bucket = &rateBucket{limiter: rate.NewLimiter(rate.Limit(1), 5)}
			s.rateBuckets[clientIP] = bucket
		}
		bucket.lastSeen = now
		// Prune idle clients so a long-running daemon cannot grow this map
		// without bound.
		if len(s.rateBuckets) > 1024 {
			for ip, b := range s.rateBuckets {
				if now.Sub(b.lastSeen) > 10*time.Minute {
					delete(s.rateBuckets, ip)
				}
			}
		}
		limiter := bucket.limiter
		s.rateMu.Unlock()

		if !limiter.Allow() {
			http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

// clientHost strips the ephemeral port from a RemoteAddr. Without this, every
// new TCP connection would get its own rate-limit bucket, making the limiter
// ineffective and letting the bucket map grow.
func clientHost(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

type ModeRequest struct {
	Mode string `json:"mode"`
}

func (s *Server) HandleMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// S4: Limit body size.
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)

	var req ModeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	var err error
	switch req.Mode {
	case "performance":
		err = s.pm.SetPerformance("API Request")
	case "powersave":
		err = s.pm.SetPowersave("API Request")
	default:
		http.Error(w, "Invalid mode. Use 'performance' or 'powersave'", http.StatusBadRequest)
		return
	}

	if err != nil {
		// S12: Log details server-side, return generic message.
		log.Printf("HandleMode: failed to set mode %q: %v", req.Mode, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to set mode"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"message":      "Mode set successfully",
		"mode":         s.pm.GetCurrentMode(),
		"tunable_mode": req.Mode,
	})
}

func (s *Server) HandleStatus(w http.ResponseWriter, r *http.Request) {
	// S14: Enforce GET method.
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	status := s.pm.GetStatus()

	resp := StatusResponse{
		Mode:             status.Mode,
		TunableMode:      status.TunableMode,
		IsIdle:           status.IsIdle,
		SecondsUntilIdle: status.SecondsUntilIdle,
		IsGameRunning:    status.IsGameRunning,
		IsGamePaused:     status.IsGamePaused,
		IsRemotePlay:     status.IsRemotePlay,
		GamePID:          status.GamePID,
		Uptime:           power.GetUptime(),
		UptimeSeconds:    power.GetUptimeSeconds(),
		Power:            s.powerMonitor.GetStatus(),
		Memory:           sysinfo.CollectMemory(),
		NetworkDevices:   status.NetworkDevices,
		SystemInfo:       s.sysInfo,
	}

	if s.smartdMonitor != nil {
		stats := s.smartdMonitor.GetStats()
		resp.Smartd = &stats
	}
	if s.nvmeMonitor != nil {
		stats := s.nvmeMonitor.GetStats()
		resp.NVMe = &stats
	}
	if s.llmMonitor != nil {
		stats := s.llmMonitor.GetStats()
		resp.LLM = &stats
	}
	if s.networkMonitor != nil {
		stats := s.networkMonitor.GetStats()
		resp.Network = &stats
	}
	if s.ledController != nil {
		stats := s.ledController.GetStats()
		resp.LED = &stats
	}
	if s.configStore != nil {
		view := s.configStore.View()
		resp.Config = &view
		resp.RestartRequired = s.configStore.RestartPending()
	}
	if s.gpuMonitor != nil {
		stats := s.gpuMonitor.GetStats()
		resp.GPU = &stats
	}
	if s.npuMonitor != nil {
		stats := s.npuMonitor.GetStats()
		resp.NPU = &stats
	}
	if s.fanMonitor != nil {
		stats := s.fanMonitor.GetStats()
		resp.Fan = &stats
	}

	resp.Health = s.buildHealth(status.IsIdle)

	writeJSON(w, http.StatusOK, resp)
}

// buildHealth assembles the health payload for /healthz and /status.
func (s *Server) buildHealth(isIdle bool) HealthResponse {
	age := s.powerMonitor.LastSampleAge()
	turbostat := "waiting"
	sampleAge := 0.0
	if age >= 0 {
		sampleAge = age.Seconds()
		if age <= 15*time.Second {
			turbostat = "ok"
		} else {
			turbostat = "stale"
		}
	}

	uptime := power.GetUptimeSeconds()
	memory := sysinfo.CollectMemory()
	metrics := s.powerMonitor.PersistenceStatus()

	nvmeHealth := "disabled"
	if s.nvmeMonitor != nil {
		nvmeHealth = s.nvmeMonitor.GetStats().HealthSummary()
	}

	llmHealth := "disabled"
	if s.llmMonitor != nil {
		llmHealth = s.llmMonitor.Health()
	}

	npuHealth := "disabled"
	if s.npuMonitor != nil {
		npuHealth = s.npuMonitor.Health()
	}

	fanHealth := "disabled"
	if s.fanMonitor != nil {
		fanHealth = s.fanMonitor.Health()
	}

	networkHealth := "disabled"
	if s.networkMonitor != nil {
		networkHealth = s.networkMonitor.Health()
	}

	ledHealth := "disabled"
	if s.ledController != nil {
		ledHealth = s.ledController.Health()
	}

	gpuFCLKHealth := "disabled"
	if s.gpuMonitor != nil {
		gpuFCLKHealth = s.gpuMonitor.FCLKHealth()
	}

	status := healthStatus(turbostat, time.Since(s.startedAt), metrics.LastError, llmHealth, npuHealth, fanHealth, nvmeHealth, networkHealth, ledHealth, gpuFCLKHealth)

	return HealthResponse{
		Status:                status,
		Version:               s.sysInfo.DaemonVersion,
		UptimeSeconds:         uptime,
		IsIdle:                isIdle,
		PowerSampleAgeSeconds: sampleAge,
		MemoryUsedPercent:     memory.UsedPercent,
		Monitors: MonitorHealth{
			Turbostat: turbostat,
			Smartd:    s.smartdMonitor != nil,
			NVMe:      nvmeHealth,
			LLM:       llmHealth,
			NPU:       npuHealth,
			Fan:       fanHealth,
			GPU:       s.gpuMonitor != nil,
			GPUFCLK:   gpuFCLKHealth,
			Network:   networkHealth,
			LED:       ledHealth,
		},
		MetricsState: metrics,
	}
}

// healthStatus derives the overall status from the individual monitors.
// turbostat "waiting" is tolerated during the first 30 seconds of uptime.
func healthStatus(turbostat string, uptime time.Duration, metricsErr, llmHealth, npuHealth, fanHealth, nvmeHealth, networkHealth, ledHealth, gpuFCLKHealth string) string {
	if turbostat == "stale" ||
		(turbostat == "waiting" && uptime > 30*time.Second) ||
		metricsErr != "" ||
		llmHealth == "error" ||
		npuHealth == "error" ||
		fanHealth == "error" ||
		networkHealth == "error" ||
		ledHealth == "error" ||
		gpuFCLKHealth == "error" ||
		(nvmeHealth != "disabled" && nvmeHealth != nvme.HealthOK) {
		return "degraded"
	}
	return "ok"
}

// HandleHealth reports daemon liveness without exposing any control-plane
// data. It is registered without auth and is safe for systemd/monitoring
// probes.
func (s *Server) HandleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	status := s.pm.GetStatus()
	writeJSON(w, http.StatusOK, s.buildHealth(status.IsIdle))
}

func (s *Server) HandleActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// S4: Drain and limit body even though we don't read it.
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	io.Copy(io.Discard, r.Body)

	s.pm.TriggerActivity()

	writeJSON(w, http.StatusOK, map[string]string{"message": "Activity triggered, idle timer reset"})
}

// HandleSmartdStats returns SMART health statistics.
func (s *Server) HandleSmartdStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.smartdMonitor == nil {
		http.Error(w, "Smartd monitoring not enabled", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, s.smartdMonitor.GetStats())
}

// HandleNPUStats returns the NPU telemetry snapshot.
func (s *Server) HandleNPUStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.npuMonitor == nil {
		http.Error(w, "NPU monitoring not enabled", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, s.npuMonitor.GetStats())
}

// HandleFanStats returns the fan controller snapshot.
func (s *Server) HandleFanStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.fanMonitor == nil {
		http.Error(w, "Fan control not enabled", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, s.fanMonitor.GetStats())
}

// fanModeRequest is the body of POST /fan/mode.
type fanModeRequest struct {
	Mode string `json:"mode"`
}

// HandleFanMode switches between EC auto and the daemon curve.
func (s *Server) HandleFanMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.fanMonitor == nil {
		http.Error(w, "Fan control not enabled", http.StatusNotFound)
		return
	}

	var req fanModeRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
		return
	}
	if req.Mode == "" {
		http.Error(w, "mode is required", http.StatusBadRequest)
		return
	}
	if s.configStore != nil {
		payload, _ := json.Marshal(map[string]any{"fan": map[string]string{"mode": req.Mode}})
		if _, _, err := s.configStore.Update(payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else if err := s.fanMonitor.SetMode(req.Mode); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"mode": req.Mode})
}

// npuPowerModeRequest is the body of POST /npu/power-mode.
type npuPowerModeRequest struct {
	Mode string `json:"mode"`
}

// HandleNPUPowerMode switches the NPU power mode.
func (s *Server) HandleNPUPowerMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.npuMonitor == nil {
		http.Error(w, "NPU monitoring not enabled", http.StatusNotFound)
		return
	}

	var req npuPowerModeRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
		return
	}
	if req.Mode == "" {
		http.Error(w, "mode is required", http.StatusBadRequest)
		return
	}
	if err := s.npuMonitor.SetPowerMode(req.Mode); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"mode": req.Mode})
}

// HandleConfig returns the sanitized file-backed configuration or applies a
// partial update.
func (s *Server) HandleConfig(w http.ResponseWriter, r *http.Request) {
	if s.configStore == nil {
		http.Error(w, "Configuration API not enabled", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{
			"config":           s.configStore.View(),
			"restart_required": s.configStore.RestartPending(),
		})
		return
	}
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	updated, restart, err := s.configStore.Update(json.RawMessage(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	view := updated.Sanitized()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":           &view,
		"restart_required": restart,
	})
}

// HandleRestart requests a graceful daemon restart.
func (s *Server) HandleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.restart == nil {
		http.Error(w, "Restart is not available", http.StatusNotImplemented)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"message": "Restarting daemon"})
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	s.restartOnce.Do(s.restart)
}

// HandleNetworkStats returns the local listening-port and firewall inventory.
func (s *Server) HandleNetworkStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.networkMonitor == nil {
		http.Error(w, "Network audit not enabled", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, s.networkMonitor.GetStats())
}

// HandleLEDStats returns the RGB keyboard controller state.
func (s *Server) HandleLEDStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.ledController == nil {
		http.Error(w, "LED control not enabled", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, s.ledController.GetStats())
}

// HandleLEDMode selects the keyboard effect: off, white or rainbow.
func (s *Server) HandleLEDMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.ledController == nil {
		http.Error(w, "LED control not enabled", http.StatusNotFound)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	var request struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
		return
	}
	if request.Mode == "" {
		http.Error(w, "mode is required", http.StatusBadRequest)
		return
	}
	if s.configStore != nil {
		payload, _ := json.Marshal(map[string]any{"led": map[string]string{"mode": request.Mode}})
		if _, _, err := s.configStore.Update(payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else if err := s.ledController.SetMode(r.Context(), request.Mode); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"mode": request.Mode})
}

// gpuFCLKModeRequest is the body of POST /gpu/fclk-mode.
type gpuFCLKModeRequest struct {
	Mode  string `json:"mode"`
	State *int   `json:"state,omitempty"`
}

// HandleGPUFCLKMode selects auto, highest or a fixed FCLK DPM state. The
// configuration store applies and verifies the hardware change before it
// persists the selection.
func (s *Server) HandleGPUFCLKMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.gpuMonitor == nil {
		http.Error(w, "GPU monitor not enabled", http.StatusNotFound)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	var req gpuFCLKModeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
		return
	}
	switch req.Mode {
	case "auto", "highest":
		if req.State != nil {
			http.Error(w, "state is only valid with mode fixed", http.StatusBadRequest)
			return
		}
	case "fixed":
		if req.State == nil || *req.State < 0 {
			http.Error(w, "a non-negative state is required with mode fixed", http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "mode must be auto, highest or fixed", http.StatusBadRequest)
		return
	}

	if s.configStore != nil {
		gpuPatch := map[string]any{
			"fclk_mode":  req.Mode,
			"fclk_index": nil,
		}
		if req.Mode == "fixed" {
			gpuPatch["fclk_index"] = *req.State
		}
		payload, err := json.Marshal(map[string]any{"gpu": gpuPatch})
		if err != nil {
			http.Error(w, "Failed to encode configuration", http.StatusInternalServerError)
			return
		}
		if _, _, err := s.configStore.Update(payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if s.gpuMonitor.FCLKRetrying() {
			if err := s.gpuMonitor.SetFCLKMode(req.Mode, req.State); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
	} else if err := s.gpuMonitor.SetFCLKMode(req.Mode, req.State); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	response := map[string]any{"mode": req.Mode}
	if req.Mode == "fixed" {
		response["state"] = *req.State
	}
	writeJSON(w, http.StatusOK, response)
}

// HandleLLMStats returns LLM request accounting statistics.
func (s *Server) HandleLLMStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.llmMonitor == nil {
		http.Error(w, "LLM accounting not enabled", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, s.llmMonitor.GetStats())
}

// HandleNVMeStats returns direct NVMe health statistics.
func (s *Server) HandleNVMeStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.nvmeMonitor == nil {
		http.Error(w, "NVMe monitoring not enabled", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, s.nvmeMonitor.GetStats())
}
