// Package yuki hands one piece of work to a Yuki service and follows the
// original request to its recorded result. It never submits a request twice.
package yuki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

var ErrChannel = errors.New("Yuki 通道設定無效")
var ErrOffline = errors.New("Yuki 服務無法連接")

// ErrHeld means that this program did not contact the service. It says nothing
// about the work there.
var ErrHeld = errors.New("沒有聯絡 Yuki 服務")

const responseLimit = 4 << 20

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)
var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// Channel is what the researcher configured. The token is named by its
// source and never copied into a file, a log or an error.
type Channel struct {
	Origin     string
	Entry      string
	DeviceID   string
	InstanceID string
	TokenEnv   string
	TokenFile  string
	Timeout    time.Duration
}

// Confirmed reports whether a recorded identity was given by this service, for
// this entry, device and instance. Only the service can name the person.
func (c Channel) Confirmed(x policy.Executor) bool {
	origin, e := Origin(c.Origin)
	return e == nil && x.Kind == "yuki" && x.Tool.Path == origin && x.DeviceID == c.DeviceID && x.InstanceID == c.InstanceID && slices.Contains(x.Destinations, "entry:"+c.Entry)
}

type Client struct {
	// Ready is asked before every contact with the service, so that nothing is
	// read or sent there under settings that do not count any more. Nil allows
	// all. Its error is passed on with ErrHeld.
	Ready func() error

	origin, entry, device, instance, token string
	http                                   *http.Client
	timeout                                time.Duration
}

func (c *Client) ready() error {
	if c.Ready != nil {
		if e := c.Ready(); e != nil {
			return fmt.Errorf("%w: %w", ErrHeld, e)
		}
	}
	return nil
}

// Refusal is an answer other than success. Code is empty unless the service
// used one of the documented error codes.
type Refusal struct {
	Status int
	Code   string
}

func (r *Refusal) Error() string { return fmt.Sprintf("Yuki 拒絕請求 %d %s", r.Status, r.Code) }

func refused(e error, code string) bool {
	var r *Refusal
	return errors.As(e, &r) && r.Code == code
}
func status(e error) int {
	var r *Refusal
	if errors.As(e, &r) {
		return r.Status
	}
	return 0
}

// Origin returns the address of a service in its one normal form. Anything that
// could carry a credential or a path is refused, and the error does not repeat it.
func Origin(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", ErrChannel
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	switch u.Scheme {
	case "https":
		if port == "443" {
			port = ""
		}
	case "http":
		// A name can be remapped, so only a literal address counts as local.
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("%w: 明文連線只限本機回環位址", ErrChannel)
		}
		if port == "80" {
			port = ""
		}
	default:
		return "", ErrChannel
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

func (c Channel) token() (string, error) {
	var token string
	switch {
	case c.TokenEnv != "" && c.TokenFile == "":
		token = os.Getenv(c.TokenEnv)
	case c.TokenFile != "" && c.TokenEnv == "":
		f, e := os.Open(c.TokenFile)
		if e != nil {
			return "", fmt.Errorf("%w: 無法讀取憑據檔", ErrChannel)
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 8193))
		if e != nil || len(b) > 8192 {
			return "", fmt.Errorf("%w: 無法讀取憑據檔", ErrChannel)
		}
		token = strings.TrimSpace(string(b))
	default:
		return "", fmt.Errorf("%w: 需指定一個憑據來源", ErrChannel)
	}
	if !bearer.MatchString(token) {
		return "", fmt.Errorf("%w: 憑據為空或格式不符", ErrChannel)
	}
	return token, nil
}

// Open reads the token once. It contacts nothing.
func Open(ch Channel) (*Client, error) {
	origin, e := Origin(ch.Origin)
	if e != nil {
		return nil, e
	}
	for _, id := range []string{ch.Entry, ch.DeviceID, ch.InstanceID} {
		if !identifier.MatchString(id) {
			return nil, fmt.Errorf("%w: 入口、設備或實例標識不符", ErrChannel)
		}
	}
	token, e := ch.token()
	if e != nil {
		return nil, e
	}
	timeout := ch.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	for _, id := range []string{origin, ch.Entry, ch.DeviceID, ch.InstanceID} {
		if strings.Contains(id, token) {
			return nil, fmt.Errorf("%w: 標識含憑據", ErrChannel)
		}
	}
	// One connection per request: a reused connection lets the transport
	// repeat a request on its own.
	return &Client{origin: origin, entry: ch.Entry, device: ch.DeviceID, instance: ch.InstanceID, token: token, timeout: timeout, http: &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: timeout},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) Origin() string { return c.origin }
func (c *Client) Entry() string  { return c.entry }

// holds reports whether a value contains the token.
func (c *Client) holds(v any) bool {
	b, e := json.Marshal(v)
	return e != nil || bytes.Contains(b, []byte(c.token))
}

// exchange returns ErrOffline when no complete answer arrived.
func (c *Client) exchange(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if e := c.ready(); e != nil {
		return 0, nil, e
	}
	var in io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return 0, nil, e
		}
		if bytes.Contains(b, []byte(c.token)) {
			return 0, nil, fmt.Errorf("%w: 請求含憑據", ErrChannel)
		}
		in = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.origin+path, in)
	if e != nil {
		return 0, nil, ErrChannel
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Yuki-Entry", c.entry)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return 0, nil, errors.Join(ErrOffline, ctx.Err())
		}
		return 0, nil, ErrOffline
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if len(b) > responseLimit {
		return resp.StatusCode, nil, fmt.Errorf("%w: 回應過長", jobs.ErrUnverified)
	}
	if e != nil {
		return 0, nil, ErrOffline
	}
	return resp.StatusCode, b, nil
}

var codes = []string{"request_conflict", "version_conflict", "precondition_failed", "not_found", "forbidden", "unauthorized"}

func (c *Client) decode(code int, b []byte) (*object, error) {
	o := &object{token: c.token, err: new(error)}
	valid := jobs.UniqueJSON(b) && json.Unmarshal(b, &o.fields) == nil && o.fields != nil
	if code >= 200 && code < 300 {
		if !valid {
			return nil, fmt.Errorf("%w: 回應不是 JSON 物件", jobs.ErrUnverified)
		}
		return o, nil
	}
	r := &Refusal{Status: code}
	var name string
	if valid && json.Unmarshal(o.fields["error"], &name) == nil && slices.Contains(codes, name) {
		r.Code = name
	}
	return nil, r
}
func (c *Client) call(ctx context.Context, method, path string, body any) (*object, error) {
	code, b, e := c.exchange(ctx, method, path, body)
	if e != nil {
		return nil, e
	}
	return c.decode(code, b)
}

// object reads required fields by their exact names. Unknown fields are
// allowed. The first missing or mistyped field decides the whole answer.
type object struct {
	fields map[string]json.RawMessage
	token  string
	err    *error
}

func (o *object) fail(name string) {
	if *o.err == nil {
		*o.err = fmt.Errorf("%w: 欄位 %s 缺失或型別不符", jobs.ErrUnverified, name)
	}
}
func (o *object) null(name string) bool {
	return bytes.Equal(bytes.TrimSpace(o.fields[name]), []byte("null"))
}
func (o *object) read(name string, x any) {
	if o.null(name) || json.Unmarshal(o.fields[name], x) != nil {
		o.fail(name)
	}
}
func (o *object) text(name string) string {
	var s string
	o.read(name, &s)
	if strings.Contains(s, o.token) {
		o.fail(name)
		return ""
	}
	return s
}
func (o *object) id(name string) string {
	s := o.text(name)
	if !identifier.MatchString(s) {
		o.fail(name)
	}
	return s
}

// nullable requires the field itself, which may hold null.
func (o *object) nullable(name string) string {
	if o.null(name) {
		return ""
	}
	return o.text(name)
}
func (o *object) number(name string) (n int64) { o.read(name, &n); return n }
func (o *object) flag(name string) (v bool)    { o.read(name, &v); return v }
func (o *object) sub(name string, b json.RawMessage) *object {
	x := &object{token: o.token, err: o.err}
	if json.Unmarshal(b, &x.fields) != nil || x.fields == nil {
		o.fail(name)
	}
	return x
}
func (o *object) child(name string) *object { return o.sub(name, o.fields[name]) }
func (o *object) list(name string) []*object {
	var items []json.RawMessage
	o.read(name, &items)
	out := make([]*object, len(items))
	for i, b := range items {
		out[i] = o.sub(name, b)
	}
	return out
}
