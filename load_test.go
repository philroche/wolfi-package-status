package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAPKIndexArchive builds a minimal APKINDEX.tar.gz holding one package.
func testAPKIndexArchive(t *testing.T) []byte {
	t.Helper()
	index := []byte("P:test-pkg\nV:1.2.3-r0\no:test-pkg\nt:1700000000\n\n")

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "APKINDEX", Mode: 0o644, Size: int64(len(index))}))
	_, err := tw.Write(index)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func Test_ExecuteSkipsRepositoriesThatDenyAccess(t *testing.T) {
	cleanupEnv, _ := testSetup()
	defer cleanupEnv()

	archive := testAPKIndexArchive(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok/APKINDEX.tar.gz":
			_, _ = w.Write(archive)
		case "/unauthorized/APKINDEX.tar.gz":
			w.WriteHeader(http.StatusUnauthorized)
		case "/forbidden/APKINDEX.tar.gz":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	DefaultAPKIndices = map[APKIndex]string{
		ENTERPRISEPACKAGES: srv.URL + "/ok/APKINDEX.tar.gz",
		EXTRAPACKAGES:      srv.URL + "/unauthorized/APKINDEX.tar.gz",
		MEMORYSAFE:         srv.URL + "/forbidden/APKINDEX.tar.gz",
	}

	execute([]string{"test-pkg"}, false, false, false, false, false, "", "token")

	out := WriteStream.(*bytes.Buffer).String()
	errOut := ErrorStream.(*bytes.Buffer).String()

	assert.Contains(t, out, "1.2.3-r0")
	assert.Contains(t, out, "in enterprise packages repository")
	assert.Contains(t, errOut, "warning: skipping extra packages repository: access denied")
	assert.Contains(t, errOut, "401 Unauthorized")
	assert.Contains(t, errOut, "warning: skipping memory safe repository: access denied")
	assert.Contains(t, errOut, "403 Forbidden")
	assert.NotContains(t, errOut, "failed to fetch package info")
}

func Test_FetchAPKIndexReportsOtherHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := fetchAPKIndex(ENTERPRISEPACKAGES, srv.URL+"/APKINDEX.tar.gz", "token")
	require.Error(t, err)
	assert.NotErrorIs(t, err, errAccessDenied)
	assert.Contains(t, err.Error(), "500 Internal Server Error")
}
