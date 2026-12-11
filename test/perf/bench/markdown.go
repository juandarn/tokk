package bench

import (
	"fmt"
	"strings"
)

// Markdown renders the whole RESULTS.md document for one run.
func Markdown(r Result) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# tokk read benchmark\n\n")
	dirty := ""
	if r.Dirty {
		dirty = " (uncommitted changes)"
	}
	w("Run %s at commit `%s`%s.\n\n", r.Date, r.Commit, dirty)

	w("## Reproduce\n\n```sh\n%s\n```\n\n", r.Command)

	w("## Machine\n\n")
	w("- Chip: %s\n- macOS: %s\n- Chrome: %s\n- Go: %s\n- CPUs: %d, memory: %d GB\n- Network: %s\n\n",
		r.Machine.Chip, r.Machine.MacOS, r.Machine.Chrome, r.Machine.Go, r.Machine.NumCPU, r.Machine.MemGB, r.Machine.Network)

	w("## Latency\n\n")
	w("Client wall time of one `tokk read --mode outline --format json` process (spawn, socket, daemon, Chrome), "+
		"in ms. Cold is the first read of each URL after the daemon started; warm is %d further reads. "+
		"Warm statistics cover successful reads only; every failure is listed in the last column.\n\n", r.WarmReads)
	b.WriteString(LatencyTable(r.Latency))
	b.WriteString("\n")

	w("## Tokens\n\n")
	w("Approximate tokens = bytes / 4 for every payload. Cells show tokens, then how many times larger the " +
		"payload is than the tokk outline. tokk covers every outline page of the URL.\n\n")
	b.WriteString(TokensTable(r.Tokens))
	b.WriteString("\n")

	w("## Parallelism\n\n")
	w("All sites read one after another vs. all of them at once as concurrent `tokk read` processes. The daemon allows %d concurrent reads; "+
		"the rest queue.\n\n", r.MaxConcurrentReads)
	b.WriteString(ParallelTable(r.Parallel))
	b.WriteString("\n")

	w("## Memory\n\n")
	w("RSS (resident set, shared pages counted per process) of the daemon and the sum of all its descendant processes (Chrome), by PID tree.\n\n")
	b.WriteString(MemoryTable(r.Memory))
	b.WriteString("\n")

	w("## Not measured\n\n")
	if len(r.NotMeasured) == 0 {
		w("No tool was skipped; individual cells that could not be measured are listed in Notes.\n")
	}
	for _, n := range r.NotMeasured {
		w("- %s\n", n)
	}
	w("\n## Notes\n\n")
	for _, n := range r.Notes {
		w("- %s\n", n)
	}
	return b.String()
}
