package bench

// Sample is one timed `tokk read` process: client wall time plus what the
// daemon answered.
type Sample struct {
	Ms       float64 `json:"ms"`
	Status   string  `json:"status"`
	Reason   string  `json:"reason,omitempty"`
	Message  string  `json:"message,omitempty"`
	ExitCode int     `json:"exit_code"`
}

// Outcome is "ok" for a success, else the reason (or the status when the
// response carried no reason).
func (s Sample) Outcome() string {
	switch {
	case s.Status == "ok":
		return "ok"
	case s.Reason != "":
		return s.Reason
	default:
		return s.Status
	}
}

// SiteResult holds the latency samples of one site: the first read after the
// daemon started touching it (cold) and the warm repeats.
type SiteResult struct {
	URL  string   `json:"url"`
	Cold Sample   `json:"cold"`
	Warm []Sample `json:"warm"`
}

// SiteTokens compares the tokk payload with every baseline for one site.
// Tokk covers all outline pages; Page1 is the first page alone.
type SiteTokens struct {
	URL       string    `json:"url"`
	Tokk      Measure   `json:"tokk"`
	Page1     Measure   `json:"tokk_page1"`
	Pages     int       `json:"pages"`
	Note      string    `json:"note,omitempty"`
	Baselines []Measure `json:"baselines"`
}

// ParallelRound is one sequential-vs-concurrent comparison over all sites.
type ParallelRound struct {
	SeqMs     float64  `json:"sequential_ms"`
	ParMs     float64  `json:"concurrent_ms"`
	SeqStatus []string `json:"sequential_outcomes,omitempty"`
	ParStatus []string `json:"concurrent_outcomes,omitempty"`
}

// Speedup is sequential over concurrent wall time.
func (r ParallelRound) Speedup() float64 {
	if r.ParMs == 0 {
		return 0
	}
	return r.SeqMs / r.ParMs
}

// Memory records the daemon process tree at three moments.
type Memory struct {
	Idle         TreeMem `json:"idle"`
	AfterSeq     TreeMem `json:"after_sequential"`
	PeakParallel TreeMem `json:"peak_parallel"`
}

// Machine describes where the numbers were taken.
type Machine struct {
	Chip    string `json:"chip"`
	MacOS   string `json:"macos"`
	Chrome  string `json:"chrome"`
	Go      string `json:"go"`
	NumCPU  int    `json:"num_cpu"`
	MemGB   int    `json:"mem_gb"`
	Network string `json:"network"`
}

// Result is the full raw output of one benchmark run.
type Result struct {
	Date               string          `json:"date"`
	Commit             string          `json:"commit"`
	Dirty              bool            `json:"dirty"`
	Command            string          `json:"command"`
	Machine            Machine         `json:"machine"`
	WarmReads          int             `json:"warm_reads"`
	MaxConcurrentReads int             `json:"daemon_max_concurrent_reads"`
	Latency            []SiteResult    `json:"latency"`
	Tokens             []SiteTokens    `json:"tokens"`
	Parallel           []ParallelRound `json:"parallel"`
	Memory             Memory          `json:"memory"`
	NotMeasured        []string        `json:"not_measured"`
	Notes              []string        `json:"notes"`
}
