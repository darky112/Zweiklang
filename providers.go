package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

var providerFailure = errors.New("provider unavailable")

// DialContext sets a deadline, but a pending HTTP upgrade can otherwise
// outlive Stop until that deadline (up to four minutes for a cold GPU).
func dialProvider(ctx context.Context, timeout time.Duration, endpoint string, headers http.Header) (*websocket.Conn, int, error) {
	var stop func() bool
	d := websocket.Dialer{HandshakeTimeout: timeout}
	d.NetDialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, addr)
		if err == nil {
			// Use the caller's context. Gorilla cancels dialCtx on success.
			stop = context.AfterFunc(ctx, func() { conn.Close() })
		}
		return conn, err
	}
	ws, resp, err := d.DialContext(ctx, endpoint, headers)
	if stop != nil {
		stop()
	}
	var status int
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			resp.Body.Close()
		}
	}
	if ctx.Err() != nil {
		if ws != nil {
			ws.Close()
		}
		return nil, status, ctx.Err()
	}
	return ws, status, err
}

type deepgram struct {
	key          string
	multichannel bool
	pauseMS      int
}

func endpointMS(pause int, multi bool) int {
	if pause != 0 {
		return pause
	}
	if multi {
		return 300
	}
	return 800
}

func (d deepgram) endpoint(s streamSpec) string {
	q := url.Values{
		"model": {"nova-3"}, "language": {"multi"}, "language_hint": {s.First, s.Second},
		"mip_opt_out": {"true"}, "encoding": {"linear16"}, "channels": {"1"}, "sample_rate": {strconv.Itoa(s.rate)},
		"interim_results": {"true"}, "punctuate": {"true"}, "endpointing": {strconv.Itoa(endpointMS(d.pauseMS, d.multichannel))}, "diarize_model": {"v1"},
	}
	if d.multichannel {
		q.Del("diarize_model")
		q.Set("multichannel", "true")
		q.Set("channels", "4")
	}
	return "wss://api.eu.deepgram.com/v1/listen?" + q.Encode()
}

type dgWord struct {
	Word       string
	Punctuated string `json:"punctuated_word"`
	Start, End float64
	Language   string
	Speaker    *int
}

type dgResult struct {
	Type        string
	Start       float64
	Duration    float64
	Final       bool  `json:"is_final"`
	SpeechFinal bool  `json:"speech_final"`
	Index       []int `json:"channel_index"`
	Channel     struct {
		Alternatives []struct {
			Transcript string
			Languages  []string
			Words      []dgWord
		}
	}
}

func (d dgResult) parse() event {
	if d.Type != "Results" || len(d.Channel.Alternatives) == 0 {
		return event{}
	}
	alt := d.Channel.Alternatives[0]
	e := event{Start: int64(math.Round(d.Start * 1e6)), Text: alt.Transcript, Final: d.Final}
	if d.Duration > 0 {
		e.End = int64(math.Round((d.Start + d.Duration) * 1e6))
	}
	if n := len(alt.Words); n > 0 {
		e.wordStart = int64(math.Round(alt.Words[0].Start * 1e6))
		e.wordEnd = int64(math.Round(alt.Words[n-1].End * 1e6))
	}
	// Hints only bias recognition. Conflicting or absent evidence requires a human.
	langs := map[string]bool{}
	for _, v := range alt.Languages {
		langs[v] = true
	}
	speaker := -1
	for i, w := range alt.Words {
		if w.Language != "" {
			langs[w.Language] = true
		}
		if w.Speaker == nil {
			speaker = -1
		} else if i == 0 {
			speaker = *w.Speaker
		} else if *w.Speaker != speaker {
			speaker = -1
		}
	}
	if speaker >= 0 && speaker < 26 {
		e.Speaker = string(rune('A' + speaker))
	}
	if len(langs) == 1 {
		for l := range langs {
			e.Lang = l
		}
	}
	return e
}

func (d deepgram) parse(r dgResult) (event, error) {
	e := r.parse()
	if !d.multichannel || e.Text == "" {
		return e, nil
	}
	if len(r.Index) != 2 || r.Index[1] != 4 || r.Index[0] < 0 || r.Index[0] >= 4 {
		return event{}, providerFailure
	}
	e.Track = r.Index[0] + 1
	e.Speaker = string(rune('A' + r.Index[0]))
	return e, nil
}

func (d deepgram) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	ws, _, err := dialProvider(ctx, 6*time.Second, d.endpoint(s), http.Header{"Authorization": {"Token " + d.key}})
	if err != nil {
		return providerFailure
	}
	defer ws.Close()
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	select {
	case out <- event{Ready: true}:
	case <-ctx.Done():
		return ctx.Err()
	}
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-audio:
				if ctx.Err() != nil {
					return
				}
				ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, b) != nil {
					return
				}
			}
		}
	}()
	if !d.multichannel {
		return readTurns(ctx, ws, out)
	}
	for {
		var r dgResult
		if ws.ReadJSON(&r) != nil || r.Type == "Error" {
			return providerFailure
		}
		e, err := d.parse(r)
		if err != nil {
			return err
		}
		if e.Text != "" {
			select {
			case out <- e:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

type google struct {
	parent string
	client *http.Client
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func googleClient(file, project string) (google, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return google{}, providerFailure
	}
	return googleFromJSON(data, project)
}

func googleFromJSON(data []byte, project string) (google, error) {
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`).MatchString(project) {
		return google{}, providerFailure
	}
	var key struct {
		Type    string
		Email   string `json:"client_email"`
		Private string `json:"private_key"`
		ID      string `json:"private_key_id"`
	}
	if json.Unmarshal(data, &key) != nil || key.Type != "service_account" || key.Email == "" {
		return google{}, providerFailure
	}
	block, _ := pem.Decode([]byte(key.Private))
	if block == nil {
		return google{}, providerFailure
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if _, ok := parsed.(*rsa.PrivateKey); err != nil || !ok {
		return google{}, providerFailure
	}
	cfg := jwt.Config{Email: key.Email, PrivateKey: []byte(key.Private), PrivateKeyID: key.ID,
		TokenURL: "https://oauth2.googleapis.com/token", Scopes: []string{"https://www.googleapis.com/auth/cloud-translation"}}
	tokenCtx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 5 * time.Second, CheckRedirect: noRedirect})
	client := &http.Client{Timeout: 7 * time.Second, CheckRedirect: noRedirect, Transport: &oauth2.Transport{Source: cfg.TokenSource(tokenCtx)}}
	return google{"projects/" + project + "/locations/europe-west1", client}, nil
}

func (g google) Translate(ctx context.Context, src, dst, text string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"sourceLanguageCode": src, "targetLanguageCode": dst, "mimeType": "text/plain",
		"contents": []string{text}, "model": g.parent + "/models/general/nmt",
	})
	if err != nil {
		return "", providerFailure
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://translate-eu.googleapis.com/v3/"+g.parent+":translateText", bytes.NewReader(body))
	if err != nil {
		return "", providerFailure
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := g.client.Do(req)
	if err != nil {
		return "", providerFailure
	}
	defer resp.Body.Close()
	var reply struct {
		Translations []struct{ TranslatedText string }
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply) != nil || len(reply.Translations) != 1 {
		return "", providerFailure
	}
	return strings.TrimSpace(reply.Translations[0].TranslatedText), nil
}
