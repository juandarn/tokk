// Command tokk-charts draws the README benchmark SVGs from a results file.
//
//	go run ./test/perf/cmd/tokk-charts test/perf/results/<file>.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/juandarn/tokk/test/perf/bench"
	"github.com/juandarn/tokk/test/perf/charts"
)

func main() {
	out := flag.String("out", "assets/bench", "output directory")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: tokk-charts [-out dir] <results.json>")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *out); err != nil {
		fmt.Fprintln(os.Stderr, "tokk-charts:", err)
		os.Exit(1)
	}
}

func run(in, out string) error {
	raw, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	var res bench.Result
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, theme := range []charts.Theme{charts.Light, charts.Dark} {
		for name, svg := range charts.Render(res, theme) {
			if err := os.WriteFile(filepath.Join(out, name), []byte(svg), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
