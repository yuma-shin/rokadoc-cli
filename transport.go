package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// Use a direct connection so environment proxy settings cannot redirect credentials.
			DialContext:            (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:      true,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    15 * time.Second,
			ResponseHeaderTimeout:  2 * time.Minute,
			IdleConnTimeout:        30 * time.Second,
			MaxResponseHeaderBytes: 1 << 20,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func requestURL(config credentials, path string, query url.Values) (*url.URL, error) {
	u, err := validateBaseURL(config.BaseURL)
	if err != nil {
		return nil, err
	}
	u.Path += path
	u.RawQuery = query.Encode()
	return u, nil
}

func (c cli) request(ctx context.Context, config credentials, method string, target *url.URL, accept, space string, body *multipartBody) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = body.reader
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return nil, errors.New("could not create rokadoc request")
	}
	request.Header.Set("api-key", config.APIKey)
	request.Header.Set("Accept", accept)
	if space != "" {
		request.Header.Set("space-id", space)
	}
	if body != nil {
		request.Header.Set("Content-Type", body.contentType)
		request.ContentLength = body.length
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, networkError(err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		return nil, httpError(response.StatusCode)
	}
	return response, nil
}

func networkError(err error) error {
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("request cancelled")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return errors.New("rokadoc request timed out")
	default:
		return errors.New("rokadoc connection failed. Check network access and the server's TLS certificate")
	}
}

func httpError(status int) error {
	if status >= 300 && status < 400 {
		return fmt.Errorf("rokadoc returned HTTP %d and the CLI refused to redirect", status)
	}
	return fmt.Errorf("rokadoc returned HTTP %d %s", status, http.StatusText(status))
}

func (c cli) resolveSpace(ctx context.Context, config credentials, name string) (string, error) {
	target, err := requestURL(config, spacesPath, nil)
	if err != nil {
		return "", err
	}
	response, err := c.request(ctx, config, http.MethodGet, target, jsonType, "", nil)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var result struct {
		Data []struct {
			ID   string `json:"space_id"`
			Name string `json:"space_name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxInputSize)).Decode(&result); err != nil || result.Data == nil {
		return "", errors.New("rokadoc returned an invalid space list")
	}
	var id string
	for _, space := range result.Data {
		if space.Name != name {
			continue
		}
		if !validPathValue(space.ID) {
			return "", errors.New("rokadoc returned an invalid space ID")
		}
		if id != "" && id != space.ID {
			return "", errors.New("more than one space has this name. Specify --space-id")
		}
		id = space.ID
	}
	if id == "" {
		return "", errors.New("no accessible space matches the exact name")
	}
	return id, nil
}

func writeResponse(response *http.Response, err error, e endpoint, out io.Writer) error {
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if e.accept != "" && e.accept != "*/*" {
		mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if mediaType != e.accept {
			return fmt.Errorf("rokadoc did not return %s", e.accept)
		}
	}
	if e.accept == eventType {
		return streamEvents(response.Body, out)
	}
	if _, err := io.Copy(out, response.Body); err != nil {
		return errors.New("could not read or write the complete rokadoc response")
	}
	return nil
}

func streamEvents(body io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), maxInputSize)
	var data strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if _, err := fmt.Fprintln(out, line); err != nil {
			return errors.New("could not write Agent Flow events")
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			if data.Len()+len(value) >= maxInputSize {
				return errors.New("the Agent Flow event exceeds 16 MiB")
			}
			data.WriteString(strings.TrimPrefix(value, " "))
			data.WriteByte('\n')
		}
		if line != "" || data.Len() == 0 {
			continue
		}
		payload := strings.TrimSpace(data.String())
		data.Reset()
		if payload == "[DONE]" {
			return nil
		}
		var event struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			return errors.New("rokadoc returned an invalid Agent Flow event")
		}
		switch event.Type {
		case "interrupt":
			return nil
		case "error":
			return errors.New("rokadoc reported an Agent Flow error")
		}
	}
	return errors.New("the Agent Flow stream ended before a completion or interrupt event")
}
