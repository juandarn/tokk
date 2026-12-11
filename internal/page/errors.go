package page

import (
	"strings"

	"github.com/juandarn/tokk/internal/protocol"
)

// NavigationError turns a Chromium net error into a reason code.
func NavigationError(err error) *protocol.Error {
	reason := protocol.ReasonNetworkError
	msg := err.Error()
	switch {
	case strings.Contains(msg, "ERR_NAME_NOT_RESOLVED"):
		reason = protocol.ReasonDNS
	case strings.Contains(msg, "ERR_CONNECTION_REFUSED"):
		reason = protocol.ReasonConnectionRefused
	case strings.Contains(msg, "ERR_CERT_"), strings.Contains(msg, "ERR_SSL_"):
		reason = protocol.ReasonTLS
	case strings.Contains(msg, "ERR_TIMED_OUT"), strings.Contains(msg, "ERR_CONNECTION_TIMED_OUT"):
		reason = protocol.ReasonTimeout
	}
	return &protocol.Error{Reason: reason, Message: msg}
}
