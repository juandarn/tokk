package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/juandarn/tokk/test/perf/bench"
)

// readReply is the part of the tokk JSON response the benchmark needs.
type readReply struct {
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Pages   int    `json:"pages"`
}

// tokkRead runs one `tokk read` process and times it end to end. stdout is
// returned verbatim so callers can size it.
func tokkRead(bin, sock, url string, page int) (bench.Sample, readReply, []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	args := []string{"read", "--mode", "outline", "--format", "json"}
	if page > 0 {
		args = append(args, "--page", strconv.Itoa(page))
	}
	args = append(args, url)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock, "TOKK_NO_AUTOSTART=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb

	start := time.Now()
	err := cmd.Run()
	elapsed := float64(time.Since(start).Microseconds()) / 1000

	s := bench.Sample{Ms: elapsed}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		s.ExitCode = ee.ExitCode()
	} else if err != nil {
		s.ExitCode = -1
	}
	var rep readReply
	if jerr := json.Unmarshal(out.Bytes(), &rep); jerr != nil {
		s.Status, s.Reason, s.Message = "unparsable", "unparsable_output", jerr.Error()+": "+errb.String()
		return s, rep, out.Bytes()
	}
	s.Status, s.Reason, s.Message = rep.Status, rep.Reason, rep.Message
	return s, rep, out.Bytes()
}
