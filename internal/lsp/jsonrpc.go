package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// MaxMessageSize is the largest message body the server reads. A frame
// that announces more is skipped and answered with an error.
const MaxMessageSize = 16 << 20

// maxHeaderLine bounds one header line, and maxHeaders their number, so a
// peer that never sends the blank line cannot make the server buffer
// without end.
const (
	maxHeaderLine = 4096
	maxHeaders    = 32
)

// JSON-RPC 2.0 and LSP error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeNotInitialized = -32002
	// The protocol's own: a request the client cancelled, and one the
	// server will not carry out as asked.
	codeRequestCancelled = -32800
	codeRequestFailed    = -32803
)

// errOversized reports a frame larger than MaxMessageSize; its body has
// been skipped and the stream is still in step.
var errOversized = errors.New("message larger than the limit")

// frameError is a frame the reader cannot get past: the stream is out of
// step and the connection is over.
type frameError struct{ msg string }

func (e *frameError) Error() string { return e.msg }

// request is an incoming message: a request when ID is set, else a
// notification.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcError is the error member of a response.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type okResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type errResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *rpcError       `json:"error"`
}

type notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// conn frames messages with Content-Length headers, as the base protocol
// of LSP does.
type conn struct {
	r  *bufio.Reader
	mu sync.Mutex // serialises writes: the diagnostics task writes too
	w  io.Writer
}

func newConn(r io.Reader, w io.Writer) *conn {
	return &conn{r: bufio.NewReaderSize(r, maxHeaderLine), w: w}
}

// read returns the body of the next message. It returns io.EOF when the
// input ends between messages, errOversized after skipping a body over
// the limit, and a *frameError when the headers make no sense.
func (c *conn) read() ([]byte, error) {
	length := -1
	for n := 0; ; n++ {
		line, err := c.r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return nil, &frameError{fmt.Sprintf("a header line is longer than %d bytes", maxHeaderLine)}
		}
		if err != nil {
			if err == io.EOF && n == 0 && len(line) == 0 {
				return nil, io.EOF
			}
			if err == io.EOF {
				return nil, &frameError{"the input ended inside a message header"}
			}
			return nil, fmt.Errorf("reading a message header: %w", err)
		}
		text := strings.TrimRight(string(line), "\r\n")
		if text == "" {
			break
		}
		if n >= maxHeaders {
			return nil, &frameError{"too many header lines"}
		}
		name, value, ok := strings.Cut(text, ":")
		if !ok {
			return nil, &frameError{fmt.Sprintf("header line %q has no colon", clip(text))}
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			v, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil || v < 0 || v > 1<<40 {
				return nil, &frameError{fmt.Sprintf("Content-Length %q is not a length", clip(strings.TrimSpace(value)))}
			}
			length = int(v)
		}
	}
	if length < 0 {
		return nil, &frameError{"a message has no Content-Length header"}
	}
	if length > MaxMessageSize {
		if _, err := io.CopyN(io.Discard, c.r, int64(length)); err != nil {
			return nil, fmt.Errorf("skipping a message of %d bytes: %w", length, err)
		}
		return nil, fmt.Errorf("%w: %d bytes, the limit is %d", errOversized, length, MaxMessageSize)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return nil, fmt.Errorf("reading a message body of %d bytes: %w", length, err)
	}
	return body, nil
}

// clip shortens text quoted in an error message.
func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}

// write sends one message.
func (c *conn) write(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding a message: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return fmt.Errorf("writing a message header: %w", err)
	}
	if _, err := c.w.Write(body); err != nil {
		return fmt.Errorf("writing a message body: %w", err)
	}
	return nil
}
