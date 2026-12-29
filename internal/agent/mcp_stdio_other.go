//go:build !unix

package agent

import "context"

func startStdio(context.Context, Extension, string) (mcpTransport, error) {
	return nil, errScope
}
