package release

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
)

const metadataBase = "https://api.github.com/repos/MetaCubeX/mihomo/releases/tags/"

func officialClient() *http.Client {
	// This trust path must not pass through a configurable prefix, accept
	// credentials, use an environment proxy or follow a downgrade.
	return &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{DisableCompression: true}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Port() != "" ||
			(r.URL.Host != "release-assets.githubusercontent.com" && r.URL.Host != "objects.githubusercontent.com") {
			return errors.New("unexpected release redirect")
		}
		return nil
	}}
}

func trustError() error {
	return diag.New("diagnostic.release.trust", "Cannot verify the official Mihomo release. Check direct HTTPS access to the GitHub release API and retry.")
}
func digestError() error {
	return diag.New("diagnostic.release.digest", "Mihomo does not match the official SHA-256 digest. Download the release again.")
}

func trustedBytes(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, trustError()
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, trustError()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, trustError()
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, trustError()
	}
	return b, nil
}

func archiveDigest(ctx context.Context, client *http.Client, r Info) (string, error) {
	if err := validRelease(r); err != nil {
		return "", err
	}
	if pin, ok := officialDigests[r.Asset]; ok {
		return pin.archive, nil
	}
	raw, err := trustedBytes(ctx, client, metadataBase+r.Version, 2<<20)
	if err != nil {
		return "", err
	}
	var meta struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name, State, Digest string
			URL                 string `json:"browser_download_url"`
			Size                int64
		}
	}
	if json.Unmarshal(raw, &meta) != nil || meta.Draft || meta.Prerelease || meta.Tag != r.Version {
		return "", trustError()
	}
	var sum string
	for _, a := range meta.Assets {
		if a.Name != r.Asset {
			continue
		}
		digest, ok := strings.CutPrefix(a.Digest, "sha256:")
		b, err := hex.DecodeString(digest)
		if sum != "" || !ok || err != nil || len(b) != sha256.Size || a.State != "uploaded" || a.URL != r.URL || a.Size <= 0 || a.Size > MaxArchiveSize || r.Size > 0 && r.Size != a.Size {
			return "", trustError()
		}
		sum = hex.EncodeToString(b)
	}
	if sum == "" {
		return "", trustError()
	}
	return sum, nil
}

func checkArchive(r io.Reader, expected string) error {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, MaxArchiveSize+1))
	if err != nil || n > MaxArchiveSize || n == 0 || hex.EncodeToString(h.Sum(nil)) != expected {
		return digestError()
	}
	return nil
}

// VerifyOfficialCore repeats provenance verification *inside* the authorization
// boundary. A user-writable receipt, filename or -v output is never sufficient.
// For an unpinned release independently re-fetch the exact archive and compare
// its decompressed digest to the requested SHA-256. The privileged installer
// checks that same digest against the file in root-owned staging.
func VerifyOfficialCore(ctx context.Context, version, asset, binarySHA string) error {
	r := Info{Version: version, Asset: asset, URL: releaseFiles + version + "/" + asset, Platform: "linux/" + runtime.GOARCH}
	if err := validRelease(r); err != nil {
		return err
	}
	if pin, ok := officialDigests[asset]; ok {
		if binarySHA != pin.binary {
			return digestError()
		}
		return nil
	}
	client := officialClient()
	defer client.CloseIdleConnections()
	sum, err := archiveDigest(ctx, client, r)
	if err != nil {
		return err
	}
	b, err := trustedBytes(ctx, client, r.URL, MaxArchiveSize)
	if err != nil {
		return err
	}
	return checkExtractedDigest(b, sum, binarySHA)
}

func checkExtractedDigest(raw []byte, archiveSHA, binarySHA string) error {
	if err := checkArchive(bytes.NewReader(raw), archiveSHA); err != nil {
		return err
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return digestError()
	}
	defer gz.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(gz, binaryLimit+1))
	if err != nil || n < 1 || n > binaryLimit || hex.EncodeToString(h.Sum(nil)) != binarySHA {
		return digestError()
	}
	return nil
}

const binaryLimit = 128 << 20

// Pairs of GitHub release asset SHA-256 and its verified uncompressed SHA-256.
// Keeping recent releases here lets an installed official core be authorized
// offline without trusting cached user metadata.
var officialDigests = map[string]struct{ archive, binary string }{
	"mihomo-linux-amd64-v1-v1.19.34.gz": {"0c07340a01408d033dda4088ea2a4c1e4d82aeed7b2f84f7c046e93b6ff3290c", "e1140de751b2848973350edcf0ba32d37a1a8ea5833019d8eb6af67151ed4f7a"},
	"mihomo-linux-amd64-v1-v1.19.35.gz": {"9380a643f794c115f4ac25ee6a78267e88992290222dea2b3e3523ae5e622ccb", "183f7f842cd7cd5d545e663c83dfa40af50dd82ed1984670157297ad1f3aa6d4"},
	"mihomo-linux-amd64-v1-v1.19.36.gz": {"5777e4707c64d3b49767509e052783345353d676df04652c50ac4795526f2f0d", "12ad3518eed389fa7469fceb5281686427a30d689e78f87f20e796473d94742b"},
	"mihomo-linux-amd64-v2-v1.19.34.gz": {"599b36d20d4fc0ef11a9423dc3694f9f8d4e24b9c52fa2b1924de9062c717d10", "bce47aeb7ff714dcadb0182af9159fa61779b36e94ce31b74a96a7eff183b545"},
	"mihomo-linux-amd64-v2-v1.19.35.gz": {"26a8e371e4332edf8e1800e884ed26cadd91e1851c3b992bd189781e9edafc02", "ab320356310bc646eb157cb0ad6e1778c7d3e7de3451d0e320ccf8f98e9d5031"},
	"mihomo-linux-amd64-v2-v1.19.36.gz": {"1fd82d96b16861a096bb4c67b5d5eb9c5ed3f6aee7d778ad42da8530a634dc20", "8b1acb6c5da8a6f7ebf3612b58aec4ec941f3d084b5df89197b7882c57535a3e"},
	"mihomo-linux-amd64-v3-v1.19.34.gz": {"a97b21d7afe5939398b5be2901c30923e8a3f1b112a4733ced5a721630a09b67", "2c34fbfe2c39f61c94c51bad32bccf6cf534282939ac9cd4c742e5b18aeac749"},
	"mihomo-linux-amd64-v3-v1.19.35.gz": {"5739d1a88def969f1d693361298005750a05285b83c480d24aead4180a5b57dd", "0d43570dd20379b86fd970d9d432c8fc142f4f887420d268702a138c25b43e1f"},
	"mihomo-linux-amd64-v3-v1.19.36.gz": {"f45ca4a506d2453049321472a72e25b02dd4ce7dfbb0b418c6573f6f4b8a129c", "e4992e2a0832a9dc199eb58539034e730de145cfb1a88ca56bf2421cae493e41"},
	"mihomo-linux-arm64-v1.19.34.gz":    {"daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f", "022da41e03ce70641a2f50c485b4f69ade8f1c7aeeece2cf1ec45c614a029441"},
	"mihomo-linux-arm64-v1.19.35.gz":    {"c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94", "482a2c247334e892356598d956d492067d100cc7cc874145b0e0c96e4529db13"},
	"mihomo-linux-arm64-v1.19.36.gz":    {"8ded8c0519e8c10cecdc0e41f1317e798c47947f7337c91a562600ab3ce60925", "12cbf5bb870769a50ca876c75220569ccb415e2aac1c2a0c23c289a1a5c778f5"},
}

// KnownCore recognizes a byte-identical local copy of a pinned upstream build.
func KnownCore(version, sha string) bool {
	assets, err := releaseAssets(version, runtime.GOARCH, 3)
	if err != nil || !stableTag.MatchString(version) {
		return false
	}
	for _, name := range assets {
		if pin, ok := officialDigests[name]; ok && pin.binary == sha {
			return true
		}
	}
	return false
}
