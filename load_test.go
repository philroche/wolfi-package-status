package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAPKIndexArchive builds a minimal APKINDEX.tar.gz holding one package.
func testAPKIndexArchive(t *testing.T) []byte {
	t.Helper()
	return testAPKIndexArchiveFrom(t, []byte("P:test-pkg\nV:1.2.3-r0\no:test-pkg\nt:1700000000\n\n"))
}

// testAPKIndexArchiveFrom builds an APKINDEX.tar.gz holding the given APKINDEX.
func testAPKIndexArchiveFrom(t *testing.T, index []byte) []byte {
	t.Helper()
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
			if _, err := w.Write(archive); err != nil {
				t.Errorf("writing test APKINDEX archive: %v", err)
			}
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

	outBuf, ok := WriteStream.(*bytes.Buffer)
	require.True(t, ok, "WriteStream is not a *bytes.Buffer")
	errBuf, ok := ErrorStream.(*bytes.Buffer)
	require.True(t, ok, "ErrorStream is not a *bytes.Buffer")
	out := outBuf.String()
	errOut := errBuf.String()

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

func Test_ExecuteFindsWolfiSourcePackages(t *testing.T) {
	cleanupEnv, resetEnv := testSetup()
	defer cleanupEnv()

	binaries := testAPKIndexArchiveFrom(t, []byte(
		"P:test-pkg\nV:1.2.3-r0\no:test-pkg\nt:1700000000\n\n"+
			"P:test-pkg-dev\nV:1.2.3-r0\no:test-pkg\nt:1700000000\n\n"))
	sources := testAPKIndexArchiveFrom(t, []byte(
		"P:test-pkg-source\nV:1.2.3-r0\no:test-pkg\nt:1700000000\n\n"))

	var sourceIndexAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		switch r.URL.Path {
		case "/os/APKINDEX.tar.gz":
			body = binaries
		case "/src/APKINDEX.tar.gz":
			sourceIndexAuth = append(sourceIndexAuth, r.Header.Get("Authorization"))
			body = sources
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if _, err := w.Write(body); err != nil {
			t.Errorf("writing test APKINDEX archive: %v", err)
		}
	}))
	defer srv.Close()

	DefaultAPKIndices = map[APKIndex]string{
		WOLFI:       srv.URL + "/os/APKINDEX.tar.gz",
		WOLFISOURCE: srv.URL + "/src/APKINDEX.tar.gz",
	}

	outBuf, ok := WriteStream.(*bytes.Buffer)
	require.True(t, ok, "WriteStream is not a *bytes.Buffer")

	// The source package has the build's origin, so it is listed with the
	// origin's subpackages.
	execute([]string{"test-pkg"}, false, false, false, true, true, "", "token")
	var pkgInfo map[string]PackageData
	require.NoError(t, json.Unmarshal(outBuf.Bytes(), &pkgInfo))
	assert.Equal(t, []string{"test-pkg-dev", "test-pkg-source"}, pkgInfo["test-pkg"].SubPackages)
	require.Len(t, pkgInfo["test-pkg"].Versions, 1)
	assert.Equal(t, string(WOLFI), pkgInfo["test-pkg"].Versions[0].Repository)

	// Queried by name, the source package reports the source repository,
	// which download-package.sh maps to apk.cgr.dev/chainguard/src.
	resetEnv()
	execute([]string{"test-pkg-source"}, false, false, false, false, false, "", "token")
	assert.Contains(t, outBuf.String(), "1.2.3-r0")
	assert.Contains(t, outBuf.String(), "in wolfi source repository")

	// The source index is public, so the token is never sent to it.
	assert.Equal(t, []string{"", ""}, sourceIndexAuth)
}
