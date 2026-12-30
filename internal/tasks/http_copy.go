package tasks

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	intConfig "github.com/jpascal/clickhouse-data-clone/internal/config"
	"github.com/pkg/errors"
)

// initialHTTPBatchBytes stays comfortably below common reverse-proxy body
// limits (nginx defaults to 1 MiB). If a proxy still rejects a batch with 413,
// flushHTTPBatch splits it in half and lowers the limit for subsequent batches.
const initialHTTPBatchBytes = 512 * 1024

const maxHTTPErrorBodyBytes = 4096

var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		// Responses are streamed as-is; no transparent decompression.
		DisableCompression: true,
		TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns:       100,
		IdleConnTimeout:    90 * time.Second,
	},
}

func isHTTPDatabase(db intConfig.Database) bool {
	return db.Scheme == "http" || db.Scheme == "https"
}

// copyTableHTTP streams table rows as JSONEachRow from the source HTTP
// interface and sends them to the destination in bounded batches. JSONEachRow
// is row-delimited and handled entirely by ClickHouse, so it supports column
// types the Go driver cannot decode (e.g. AggregateFunction).
func copyTableHTTP(ctx context.Context, cfg *intConfig.Config, tableName, filter string) error {
	sourceQuery := fmt.Sprintf("SELECT * FROM %s.%s", cfg.Source.Name, tableName)
	if filter != "" {
		sourceQuery += " WHERE " + filter
	}
	sourceQuery += " FORMAT JSONEachRow"

	sourceReq, err := newClickHouseHTTPRequest(ctx, cfg.Source, cfg.Source.Name, sourceQuery, nil)
	if err != nil {
		return errors.Wrap(err, "source.request")
	}
	sourceResp, err := httpClient.Do(sourceReq)
	if err != nil {
		return errors.Wrap(err, "source.select")
	}
	defer sourceResp.Body.Close()
	if sourceResp.StatusCode != http.StatusOK {
		return errors.Wrap(httpResponseError(sourceResp), "source.select")
	}

	insertQuery := fmt.Sprintf("INSERT INTO %s.%s FORMAT JSONEachRow", cfg.Destination.Name, tableName)
	reader := bufio.NewReaderSize(sourceResp.Body, 64*1024)

	limit := initialHTTPBatchBytes
	var batch [][]byte
	batchBytes := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := flushHTTPBatch(ctx, cfg, insertQuery, batch, &limit); err != nil {
			return err
		}
		batch = nil
		batchBytes = 0
		return nil
	}

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			batch = append(batch, line)
			batchBytes += len(line)
			if batchBytes >= limit {
				if err := flush(); err != nil {
					return errors.Wrap(err, "destination.insert")
				}
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return errors.Wrap(readErr, "source.read")
			}
			break
		}
	}
	if err := flush(); err != nil {
		return errors.Wrap(err, "destination.insert")
	}
	return nil
}

func flushHTTPBatch(ctx context.Context, cfg *intConfig.Config, insertQuery string, batch [][]byte, limit *int) error {
	if len(batch) == 0 {
		return nil
	}

	err := postHTTPBatch(ctx, cfg, insertQuery, batch)
	if err == nil {
		return nil
	}
	if !isPayloadTooLarge(err) || len(batch) == 1 {
		return err
	}

	half := len(batch) / 2
	halfBytes := 0
	for _, line := range batch[:half] {
		halfBytes += len(line)
	}
	if halfBytes < *limit {
		*limit = halfBytes
	}
	if err := flushHTTPBatch(ctx, cfg, insertQuery, batch[:half], limit); err != nil {
		return err
	}
	return flushHTTPBatch(ctx, cfg, insertQuery, batch[half:], limit)
}

func postHTTPBatch(ctx context.Context, cfg *intConfig.Config, insertQuery string, batch [][]byte) error {
	data := bytes.Join(batch, nil)
	req, err := newClickHouseHTTPRequest(ctx, cfg.Destination, cfg.Destination.Name, insertQuery, bytes.NewReader(data))
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return httpResponseError(resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func newClickHouseHTTPRequest(ctx context.Context, db intConfig.Database, database, query string, body io.Reader) (*http.Request, error) {
	endpoint := url.URL{
		Scheme: db.Scheme,
		Host:   db.Host,
		Path:   "/",
	}
	params := url.Values{}
	params.Set("database", database)
	params.Set("query", query)
	endpoint.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), body)
	if err != nil {
		return nil, err
	}
	// ClickHouse accepts credentials via these headers; clickhouse-go uses the
	// same headers for HTTP(S) connections.
	req.Header.Set("X-ClickHouse-User", db.User)
	req.Header.Set("X-ClickHouse-Key", db.Password)
	req.Header.Set("User-Agent", "data-clone/0.0.1")
	return req, nil
}

func httpResponseError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxHTTPErrorBodyBytes))
	return fmt.Errorf("unexpected status %s: %s", resp.Status, strings.TrimSpace(string(body)))
}

func isPayloadTooLarge(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "413") ||
		strings.Contains(msg, "payload too large") ||
		strings.Contains(msg, "entity too large")
}
