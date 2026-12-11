package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

type Scheme string

// errAccessDenied means the repository refused the request (HTTP 401 or 403),
// usually because the auth token is not entitled to that repository.
var errAccessDenied = errors.New("access denied")

var (
	HTTPS Scheme = "https"
	HTTP  Scheme = "https"
	FILE  Scheme = "file"
)

func parseScheme(ref string) (Scheme, error) {
	parts := strings.SplitAfterN(ref, "://", 2)
	if len(parts) == 2 {
		sch := parts[0]
		switch sch {
		case "http://":
			return HTTP, nil
		case "https://":
			return HTTPS, nil
		default:
			// TODO: add OCI Support?
			return "", fmt.Errorf("unknown ref scheme found")
		}
	} else {
		return FILE, nil
	}
}

func fetchAPKIndex(index APKIndex, ref, httpBasicAuthPassword string) (io.ReadCloser, error) {
	scheme, err := parseScheme(ref)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch APKIndex data: %w", err)
	}
	switch scheme {
	case HTTPS:
		req, err := http.NewRequest("GET", ref, nil)
		if err != nil {
			return nil, fmt.Errorf("error creating request: %w", err)
		}

		// Add the auth token to the request header but only for non public repositories
		if httpBasicAuthPassword != "" && !isPublic(index) {
			encodedAuth := base64.StdEncoding.EncodeToString([]byte("user:" + httpBasicAuthPassword))
			req.Header.Set("Authorization", "Basic "+encodedAuth)
		}
		req.Header.Set("Accept", "application/gzip")
		req.Header.Add("User-Agent", UserAgent)

		// Send the request via a client
		resp, err := DefaultHTTPClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("failed to download APKINDEX file %s: %w", ref, err)
		}

		switch resp.StatusCode {
		case http.StatusOK:
			return resp.Body, nil
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, closeBody(resp.Body, fmt.Errorf("%w: %s returned %s", errAccessDenied, ref, resp.Status))
		default:
			return nil, closeBody(resp.Body, fmt.Errorf("failed to download APKINDEX file %s: %s", ref, resp.Status))
		}
	case FILE:
		file, err := os.Open(ref)
		if err != nil {
			return nil, fmt.Errorf("failed to open APKINDEX file %s: %w", ref, err)
		}
		return file, nil
	default:
		return nil, fmt.Errorf("%s scheme not support for apk index reference", scheme)
	}
}

// closeBody closes a response body that will not be read and adds any close
// error to err.
func closeBody(body io.Closer, err error) error {
	if closeErr := body.Close(); closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return err
}

// isPublic reports whether a repository is readable without an auth token.
// The token is not sent to these, so an expired or unentitled token cannot
// stop them being read.
func isPublic(index APKIndex) bool {
	return index == WOLFI || index == WOLFISOURCE
}
