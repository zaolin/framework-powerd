package gpu

import "time"

type Stats struct {
	VRAMUsedBytes   int64     `json:"vram_used_bytes"`
	VRAMTotalBytes  int64     `json:"vram_total_bytes"`
	VRAMFreeBytes   int64     `json:"vram_free_bytes"`
	VRAMUsedPercent float64   `json:"vram_used_percent"`
	GTTUsedBytes    int64     `json:"gtt_used_bytes"`
	GTTTotalBytes   int64     `json:"gtt_total_bytes"`
	GTTFreeBytes    int64     `json:"gtt_free_bytes"`
	GTTUsedPercent  float64   `json:"gtt_used_percent"`
	CPUUsagePercent float64   `json:"cpu_usage_percent"`
	CPUTemperatureC int       `json:"cpu_temperature_celsius,omitempty"`
	TemperatureC    int       `json:"temperature_celsius"`
	PowerWatts      float64   `json:"power_watts"`
	FCLK            FCLKStats `json:"fclk"`
	LastUpdate      time.Time `json:"last_update"`
}

// FCLKState is one numeric Data Fabric clock DPM level.
type FCLKState struct {
	Index        int  `json:"index"`
	FrequencyMHz int  `json:"frequency_mhz"`
	Active       bool `json:"active"`
}

// FCLKStats describes the desired and observed Data Fabric clock state.
type FCLKStats struct {
	Supported          bool        `json:"supported"`
	ConfiguredMode     string      `json:"configured_mode"`
	ConfiguredIndex    *int        `json:"configured_index,omitempty"`
	PerformanceLevel   string      `json:"performance_level,omitempty"`
	ActiveIndex        *int        `json:"active_index,omitempty"`
	ActiveFrequencyMHz *int        `json:"active_frequency_mhz,omitempty"`
	States             []FCLKState `json:"states,omitempty"`
	Pending            bool        `json:"pending,omitempty"`
	Retrying           bool        `json:"retrying,omitempty"`
	LastError          string      `json:"last_error,omitempty"`
	LastUpdate         time.Time   `json:"last_update"`
}

type CPUStats struct {
	User    uint64
	Nice    uint64
	System  uint64
	Idle    uint64
	IOWait  uint64
	IRQ     uint64
	SoftIRQ uint64
	Steal   uint64
	Total   uint64
}
