package bench

// ApproxTokens is the single token estimator used for every payload in the
// benchmark: bytes/4, the same rule the daemon uses for its "tokens" field.
func ApproxTokens(bytes int) int { return bytes / 4 }

// Measure is one payload size. A non-empty Err means it was not measured and
// Bytes/Tokens carry no information.
type Measure struct {
	Name   string `json:"name"`
	Bytes  int    `json:"bytes"`
	Tokens int    `json:"tokens"`
	Err    string `json:"not_measured,omitempty"`
}

// NewMeasure builds a measured payload of the given size in bytes.
func NewMeasure(name string, bytes int) Measure {
	return Measure{Name: name, Bytes: bytes, Tokens: ApproxTokens(bytes)}
}

// NotMeasured records why a payload could not be measured.
func NotMeasured(name, why string) Measure { return Measure{Name: name, Err: why} }

// Measured reports whether the payload carries real numbers.
func (m Measure) Measured() bool { return m.Err == "" }

// Ratio returns baseline tokens divided by tokk tokens: how many times larger
// the baseline is. It is unavailable when either side was not measured or the
// tokk payload estimates to zero tokens.
func Ratio(baseline, tokk Measure) (float64, bool) {
	if !baseline.Measured() || !tokk.Measured() || tokk.Tokens == 0 {
		return 0, false
	}
	return float64(baseline.Tokens) / float64(tokk.Tokens), true
}
