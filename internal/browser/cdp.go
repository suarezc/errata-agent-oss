package browser

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const cdpWall = 30 * time.Second

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type cdpVersion struct {
	Browser              string `json:"Browser"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func cdpGet(ctx context.Context, base, path string, into any) error {
	ctx, cancel := cdpDeadline(ctx)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s%s answered %d: %s", base, path, response.StatusCode,
			strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, into)
}

func cdpDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, set := ctx.Deadline(); set {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, cdpWall)
}

func cdpBrowserURL(ctx context.Context, base string) (string, error) {
	var version cdpVersion
	if err := cdpGet(ctx, base, "/json/version", &version); err != nil {
		return "", err
	}
	if strings.TrimSpace(version.WebSocketDebuggerURL) == "" {
		return "", fmt.Errorf("%s/json/version named no websocket endpoint", base)
	}
	return version.WebSocketDebuggerURL, nil
}

func cdpFirstPage(ctx context.Context, base string) (cdpTarget, error) {
	var targets []cdpTarget
	if err := cdpGet(ctx, base, "/json/list", &targets); err != nil {
		return cdpTarget{}, err
	}
	for _, target := range targets {
		if target.Type == "page" && strings.TrimSpace(target.WebSocketDebuggerURL) != "" {
			return target, nil
		}
	}
	return cdpTarget{}, errors.New("the browser has no page open to photograph")
}

func cdpCall(ctx context.Context, wsURL, method string, params map[string]any) (json.RawMessage, error) {
	conn, err := dialCDP(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	const id = 1
	request, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if err := conn.send(request); err != nil {
		return nil, err
	}
	for {
		text, err := conn.receive()
		if err != nil {
			return nil, fmt.Errorf("the browser stopped answering %s: %w", method, err)
		}
		var answer struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(text, &answer); err != nil {
			continue
		}
		if answer.ID != id {

			continue
		}
		if answer.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, answer.Error.Message)
		}
		return answer.Result, nil
	}
}

const cdpMaxFrame = 64 << 20

type wsConn struct {
	conn net.Conn
	read *bufio.Reader
}

func (c *wsConn) Close() error { return c.conn.Close() }

func dialCDP(ctx context.Context, wsURL string) (*wsConn, error) {
	parsed, err := url.Parse(wsURL)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "ws" {
		return nil, fmt.Errorf("%s is not a DevTools websocket endpoint", wsURL)
	}
	deadline := time.Now().Add(cdpWall)
	if set, ok := ctx.Deadline(); ok && set.Before(deadline) {
		deadline = set
	}
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "tcp", parsed.Host)
	if err != nil {
		return nil, fmt.Errorf("the browser would not take a DevTools connection: %w", err)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, err
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])
	path := parsed.RequestURI()
	handshake := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + parsed.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(conn, handshake); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	request, _ := http.NewRequest(http.MethodGet, "http://"+parsed.Host+path, nil)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		conn.Close()
		return nil, err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return nil, fmt.Errorf("the browser answered the DevTools connection %s", response.Status)
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if response.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		conn.Close()
		return nil, errors.New("the browser's websocket handshake did not check out")
	}
	return &wsConn{conn: conn, read: reader}, nil
}

func (c *wsConn) send(payload []byte) error {
	header := []byte{0x81}
	length := len(payload)
	switch {
	case length < 126:
		header = append(header, byte(0x80|length))
	case length < 1<<16:
		header = append(header, 0x80|126, byte(length>>8), byte(length))
	default:
		header = append(header, 0x80|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(length))
		header = append(header, size[:]...)
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	masked := make([]byte, length)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	if _, err := c.conn.Write(append(header, masked...)); err != nil {
		return err
	}
	return nil
}

func (c *wsConn) receive() ([]byte, error) {
	var message []byte
	for {
		final, opcode, payload, err := c.frame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case 0x0, 0x1, 0x2:
			message = append(message, payload...)
			if final {
				return message, nil
			}
		case 0x8:
			return nil, io.EOF
		case 0x9:
			if err := c.pong(payload); err != nil {
				return nil, err
			}
		case 0xA:
		default:
			return nil, fmt.Errorf("the browser sent websocket opcode %d", opcode)
		}
	}
}

func (c *wsConn) frame() (bool, byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(c.read, head[:]); err != nil {
		return false, 0, nil, err
	}
	final := head[0]&0x80 != 0
	opcode := head[0] & 0x0F
	length := int64(head[1] & 0x7F)
	switch length {
	case 126:
		var size [2]byte
		if _, err := io.ReadFull(c.read, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = int64(binary.BigEndian.Uint16(size[:]))
	case 127:
		var size [8]byte
		if _, err := io.ReadFull(c.read, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = int64(binary.BigEndian.Uint64(size[:]))
	}
	if length < 0 || length > cdpMaxFrame {
		return false, 0, nil, fmt.Errorf("the browser sent a %d-byte websocket frame", length)
	}
	if head[1]&0x80 != 0 {

		return false, 0, nil, errors.New("the browser masked a frame it should not have")
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.read, payload); err != nil {
		return false, 0, nil, err
	}
	return final, opcode, payload, nil
}

func (c *wsConn) pong(payload []byte) error {
	header := []byte{0x8A, byte(0x80 | len(payload))}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	masked := make([]byte, len(payload))
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	_, err := c.conn.Write(append(header, masked...))
	return err
}

func cdpScreenshot(ctx context.Context, base string) ([]byte, error) {
	page, err := cdpFirstPage(ctx, base)
	if err != nil {
		return nil, err
	}
	result, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.captureScreenshot",
		map[string]any{"format": "png", "captureBeyondViewport": false})
	if err != nil {
		return nil, err
	}
	return cdpPNG(result)
}

func cdpPageShot(ctx context.Context, base string) ([]byte, error) {
	page, err := cdpFirstPage(ctx, base)
	if err != nil {
		return nil, err
	}
	metrics, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.getLayoutMetrics", nil)
	if err != nil {
		return nil, err
	}
	var layout struct {
		Content struct {
			Width, Height float64
		} `json:"cssContentSize"`
	}
	if err := json.Unmarshal(metrics, &layout); err != nil {
		return nil, err
	}
	if layout.Content.Width <= 0 || layout.Content.Height <= 0 {
		return nil, errors.New("the browser gave the page no size")
	}
	result, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.captureScreenshot",
		map[string]any{"format": "png", "captureBeyondViewport": true,
			"clip": map[string]any{"x": 0, "y": 0, "width": layout.Content.Width,
				"height": min(layout.Content.Height, PageShotTallest), "scale": 1}})
	if err != nil {
		return nil, err
	}
	return cdpPNG(result)
}

func cdpPNG(result json.RawMessage) ([]byte, error) {
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(result, &shot); err != nil {
		return nil, err
	}
	png, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return nil, fmt.Errorf("the screenshot did not come back as base64: %w", err)
	}
	if len(png) == 0 {
		return nil, errors.New("the browser answered the screenshot with no bytes")
	}
	return png, nil
}

func cdpPrintPDF(ctx context.Context, base, html string) ([]byte, error) {
	page, err := cdpFirstPage(ctx, base)
	if err != nil {
		return nil, err
	}
	tree, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.getFrameTree", nil)
	if err != nil {
		return nil, err
	}
	var frames struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := json.Unmarshal(tree, &frames); err != nil {
		return nil, err
	}
	frame := frames.FrameTree.Frame.ID
	if strings.TrimSpace(frame) == "" {
		return nil, errors.New("the browser named no frame to put the page in")
	}
	if _, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.setDocumentContent",
		map[string]any{"frameId": frame, "html": html}); err != nil {
		return nil, err
	}
	result, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.printToPDF", map[string]any{
		"printBackground":   true,
		"paperWidth":        PaperWidthInches,
		"paperHeight":       PaperHeightInches,
		"preferCSSPageSize": true,
	})
	if err != nil {
		return nil, err
	}
	var printed struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(result, &printed); err != nil {
		return nil, err
	}
	pdf, err := base64.StdEncoding.DecodeString(printed.Data)
	if err != nil {
		return nil, fmt.Errorf("the print did not come back as base64: %w", err)
	}
	if len(pdf) == 0 {
		return nil, errors.New("the browser answered the print with no bytes")
	}
	return pdf, nil
}
