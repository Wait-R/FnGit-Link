// Package release 定义 Fn统一网关 Windows 客户端独立发布使用的版本、签名清单与 GitHub Releases 读取规则。
// 飞牛端订阅缓存和 Windows 客户端自更新共用本包，避免两端对清单格式产生分歧。
package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	// Product 和 Platform 必须与签名清单内的字段完全一致。
	Product         = "gateway-windows"
	Platform        = "windows-x64"
	Repository      = "Wait-R/FnGit-Link"
	TagPrefix       = "gateway-windows-v"
	MaxManifestSize = 64 << 10
	MaxSignature    = 1 << 10
	MaxPackageSize  = 128 << 20
	MaxNotes        = 16 << 10
	MaxReleases     = 200
)

// ValidVersion 接受 X.Y.Z 或 X.Y.Z-N，各段最多四位数字。
func ValidVersion(raw string) bool {
	if len(raw) == 0 || len(raw) > 24 {
		return false
	}
	core, suffix, hasSuffix := strings.Cut(raw, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 || len(p) > 4 {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	if hasSuffix {
		if len(suffix) == 0 || len(suffix) > 4 {
			return false
		}
		for _, c := range suffix {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

// Version 使用纯数字段；修订号缺省为 0，因此 0.3.0-10 高于 0.3.0-2。
type Version struct {
	Major, Minor, Patch, Revision int
}

func ParseVersion(raw string) (Version, bool) {
	if !ValidVersion(raw) {
		return Version{}, false
	}
	core, suffix, _ := strings.Cut(raw, "-")
	parts := strings.Split(core, ".")
	toInt := func(s string) int {
		n := 0
		for _, c := range s {
			n = n*10 + int(c-'0')
		}
		return n
	}
	v := Version{Major: toInt(parts[0]), Minor: toInt(parts[1]), Patch: toInt(parts[2])}
	if suffix != "" {
		v.Revision = toInt(suffix)
	}
	return v, true
}

func (v Version) String() string {
	if v.Revision > 0 {
		return fmt.Sprintf("%d.%d.%d-%d", v.Major, v.Minor, v.Patch, v.Revision)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Compare 数值比较版本。无效版本视为低于任何有效版本；两者都无效时返回 0。
func Compare(a, b string) int {
	va, oka := ParseVersion(a)
	vb, okb := ParseVersion(b)
	if !oka && !okb {
		return 0
	}
	if !oka {
		return -1
	}
	if !okb {
		return 1
	}
	if va.Major != vb.Major {
		if va.Major < vb.Major {
			return -1
		}
		return 1
	}
	if va.Minor != vb.Minor {
		if va.Minor < vb.Minor {
			return -1
		}
		return 1
	}
	if va.Patch != vb.Patch {
		if va.Patch < vb.Patch {
			return -1
		}
		return 1
	}
	if va.Revision != vb.Revision {
		if va.Revision < vb.Revision {
			return -1
		}
		return 1
	}
	return 0
}

// FileName 是发布附件和下载名的唯一合法形式。
func FileName(version string) string { return "FnGateway-" + version + "-windows-x64.exe" }

func Tag(version string) string { return TagPrefix + version }

func VersionFromTag(tag string) (string, bool) {
	v, ok := strings.CutPrefix(tag, TagPrefix)
	if !ok || !ValidVersion(v) {
		return "", false
	}
	return v, true
}

// Manifest 是 update.json 的字段集合。字段名和含义发布后保持兼容。
type Manifest struct {
	Product  string `json:"product"`
	Platform string `json:"platform"`
	Version  string `json:"version"`
	MinFnOS  string `json:"minFnOS"`
	FileName string `json:"fileName"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Notes    string `json:"notes"`
}

// ValidateManifest 校验清单语义；expectVersion 非空时还要求版本完全一致。
func ValidateManifest(raw []byte, expectVersion string) (Manifest, error) {
	var m Manifest
	if len(raw) == 0 || len(raw) > MaxManifestSize {
		return m, errors.New("发布清单大小无效")
	}
	if !utf8.Valid(raw) {
		return m, errors.New("发布清单编码无效")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, errors.New("发布清单格式错误")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Manifest{}, errors.New("发布清单包含多余内容")
	}
	if m.Product != Product || m.Platform != Platform {
		return Manifest{}, errors.New("发布清单的产品或平台不匹配")
	}
	if !ValidVersion(m.Version) {
		return Manifest{}, errors.New("发布清单版本无效")
	}
	if expectVersion != "" && m.Version != expectVersion {
		return Manifest{}, errors.New("发布清单版本与发布标签不一致")
	}
	if !ValidVersion(m.MinFnOS) {
		return Manifest{}, errors.New("发布清单最低飞牛版本无效")
	}
	if m.FileName != FileName(m.Version) {
		return Manifest{}, errors.New("发布清单文件名与版本不一致")
	}
	if m.Size <= 0 || m.Size > MaxPackageSize {
		return Manifest{}, errors.New("发布清单安装包大小无效")
	}
	if len(m.SHA256) != 64 {
		return Manifest{}, errors.New("发布清单摘要格式错误")
	}
	if _, err := hex.DecodeString(m.SHA256); err != nil || strings.ToLower(m.SHA256) != m.SHA256 {
		return Manifest{}, errors.New("发布清单摘要格式错误")
	}
	if len(m.Notes) > MaxNotes || !utf8.ValidString(m.Notes) {
		return Manifest{}, errors.New("发布说明过长或编码无效")
	}
	for _, c := range m.Notes {
		if c == 0 {
			return Manifest{}, errors.New("发布说明包含非法字符")
		}
	}
	return m, nil
}

// SignManifest 以 Ed25519 对清单原始字节签名，返回单行 Base64。
func SignManifest(private ed25519.PrivateKey, raw []byte) (string, error) {
	if len(private) != ed25519.PrivateKeySize {
		return "", errors.New("签名私钥无效")
	}
	sig := ed25519.Sign(private, raw)
	return base64.StdEncoding.EncodeToString(sig) + "\n", nil
}

// Verifier 只持有可信公钥。只验证原始清单字节的签名，再做语义校验。
type Verifier struct{ Keys []ed25519.PublicKey }

func NewVerifier(keys ...ed25519.PublicKey) Verifier {
	v := Verifier{}
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize {
			v.Keys = append(v.Keys, append(ed25519.PublicKey(nil), k...))
		}
	}
	return v
}

func ParsePublicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("发布公钥格式无效")
	}
	return ed25519.PublicKey(raw), nil
}

func ParsePrivateKey(text string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, errors.New("签名私钥格式无效")
	}
	if len(raw) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(raw), nil
	}
	if len(raw) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(raw), nil
	}
	return nil, errors.New("签名私钥长度无效")
}

// VerifyManifest 验证签名后返回通过语义校验的清单。
func (v Verifier) VerifyManifest(raw []byte, signature string, expectVersion string) (Manifest, error) {
	if len(v.Keys) == 0 {
		return Manifest{}, errors.New("未配置可信发布公钥")
	}
	if len(signature) > MaxSignature || !utf8.ValidString(signature) {
		return Manifest{}, errors.New("发布清单签名格式无效")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Manifest{}, errors.New("发布清单签名格式无效")
	}
	ok := false
	for _, key := range v.Keys {
		if ed25519.Verify(key, raw, sig) {
			ok = true
			break
		}
	}
	if !ok {
		return Manifest{}, errors.New("发布清单签名未通过验证")
	}
	return ValidateManifest(raw, expectVersion)
}

// Digest 计算 SHA-256 小写十六进制。
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
