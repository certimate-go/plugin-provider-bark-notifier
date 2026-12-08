package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	ServerURL string `json:"serverUrl"`
	DeviceKey string `json:"deviceKey"`
}

type optionsConfig struct {
	Group    string `json:"group"`
	Sound    string `json:"sound"`
	Level    string `json:"level"`
	Badge    string `json:"badge"`
	AutoCopy bool   `json:"autoCopy"`
	Copy     string `json:"copy"`
	Icon     string `json:"icon"`
	Archive  bool   `json:"archive"`
	URL      string `json:"url"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}
	var options optionsConfig
	if req.ExtendedConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.ExtendedConfigJSON), &options); err != nil {
			return nil, errors.New("invalid notification config configuration")
		}
	}

	if strings.TrimSpace(access.DeviceKey) == "" {
		return nil, errors.New("deviceKey is required")
	}

	if err := notify(ctx, access, options, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

func notify(ctx context.Context, access accessConfig, options optionsConfig, subject, message string) error {
	serverURL := access.ServerURL
	if serverURL == "" {
		serverURL = "https://api.day.app"
	}
	endpoint, err := parseURL(serverURL)
	if err != nil {
		return err
	}

	group := options.Group
	if group == "" {
		group = "Certimate"
	}
	payload := map[string]any{
		"device_key": access.DeviceKey, "title": subject, "body": message, "group": group,
	}
	for name, value := range map[string]string{
		"sound": options.Sound, "level": options.Level, "copy": options.Copy,
		"icon": options.Icon, "url": options.URL,
	} {
		if value != "" {
			payload[name] = value
		}
	}
	if options.Badge != "" {
		badge, err := strconv.Atoi(options.Badge)
		if err != nil || badge < 0 {
			return errors.New("badge must be a nonnegative integer")
		}
		payload["badge"] = badge
	}
	if options.AutoCopy {
		payload["autoCopy"] = "1"
	}
	if options.Archive {
		payload["isArchive"] = "1"
	}

	body, err := sendJSON(ctx, endpoint.JoinPath("push").String(), nil, payload)
	if err != nil {
		return err
	}
	var response struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Code != 200 {
		return errors.New("Bark rejected the notification")
	}
	return nil
}

func sendJSON(ctx context.Context, endpoint string, headers http.Header, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("failed to encode notification")
	}
	return send(ctx, http.MethodPost, endpoint, "application/json", bytes.NewReader(body), headers)
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func send(ctx context.Context, method, endpoint, contentType string, body io.Reader, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid notification URL")
	}
	for name, values := range headers {
		request.Header[name] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("request to provider failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, errors.New("failed to read provider response")
	}
	return data, nil
}

func parseURL(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return nil, errors.New("notification URL must be an HTTP or HTTPS URL without user information or a fragment")
	}
	return endpoint, nil
}
