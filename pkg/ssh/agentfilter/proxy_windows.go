package agentfilter

import (
	"context"
	"errors"
	"io"
)

func SocketPath(string, []string) (string, error) {
	return "", errors.New("SSH agent key filtering currently requires Linux or macOS")
}

func Acquire(context.Context, string, string, []string) (io.Closer, error) {
	return nil, errors.New("SSH agent key filtering currently requires Linux or macOS")
}

func Serve(context.Context, string, string, []string) error {
	return errors.New("SSH agent key filtering currently requires Linux or macOS")
}

func SourceSocket(socket string) string { return socket }
