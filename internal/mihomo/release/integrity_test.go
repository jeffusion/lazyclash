package release

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func testDigest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Transfer tests exercise gzip errors, length and interruption independently.
func skipArchiveCheck(io.Reader) error { return nil }

func TestOfficialDigestRejectsMissingMetadataAndTransplants(t *testing.T) {
	r, archive := releaseFixture(t, "v1.2.3")
	sum := testDigest(archive)
	doc := fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"state":"uploaded","size":%d,"browser_download_url":%q,"digest":"sha256:%s"}]}`, r.Version, r.Asset, len(archive), r.URL, sum)
	for _, body := range []string{doc, strings.ReplaceAll(doc, "v1.2.3", "v1.2.4"), strings.Replace(doc, "sha256:", "sha1:", 1), strings.Replace(doc, r.URL, "https://example.org", 1), strings.Replace(doc, "uploaded", "deleted", 1), strings.Replace(doc, sum, "", 1), strings.Replace(doc, "{", `{"draft":true,`, 1), doc + "{}"} {
		c := &http.Client{Transport: downloadTransportFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != metadataBase+r.Version {
				t.Fatal("digest lookup used a configurable source")
			}
			return fixtureResponse(req, 200, "application/json", []byte(body)), nil
		})}
		got, err := archiveDigest(t.Context(), c, r)
		if (err == nil) != (body == doc) || err == nil && got != sum {
			t.Fatalf("unexpected digest response: %v", err)
		}
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	gz.Close()
	if checkExtractedDigest(archive, sum, testDigest(b)) != nil || checkExtractedDigest(archive, sum, sum) == nil || checkExtractedDigest(archive, testDigest(b), testDigest(b)) == nil {
		t.Fatal("must verify both the archive and staged core")
	}
}
