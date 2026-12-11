// Package page runs the injected scripts against a rod page.
package page

import (
	"encoding/json"
	"fmt"

	"github.com/go-rod/rod"

	"github.com/juandarn/tokk/internal/page/script"
	"github.com/juandarn/tokk/internal/protocol"
)

// Outline evaluates the outline script in p and returns its nodes.
func Outline(p *rod.Page) ([]protocol.Node, error) {
	res, err := p.Eval("() => " + script.Outline)
	if err != nil {
		return nil, fmt.Errorf("outline script: %w", err)
	}
	var nodes []protocol.Node
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &nodes); err != nil {
		return nil, fmt.Errorf("decode outline: %w", err)
	}
	return nodes, nil
}
