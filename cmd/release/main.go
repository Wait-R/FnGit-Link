// cmd/release 是 Fn统一网关 Windows 独立发布的本地签名与核对工具。
// 它不访问网络、不上传任何文件，生产发布私钥由发布者保管在仓库之外。
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"fngitlink/internal/release"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: release <keygen|manifest|verify> [参数]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "manifest":
		err = manifestCmd(os.Args[2:])
	case "verify":
		err = verifyCmd(os.Args[2:])
	default:
		err = errors.New("未知子命令")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "失败："+err.Error())
		os.Exit(1)
	}
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	private := fs.String("private", "", "Ed25519 私钥输出路径（仓库外）")
	public := fs.String("public", "", "公钥输出路径")
	force := fs.Bool("force", false, "覆盖已有文件")
	if fs.Parse(args) != nil || *private == "" || *public == "" {
		return errors.New("请指定 -private 与 -public")
	}
	if !*force {
		for _, p := range []string{*private, *public} {
			if _, err := os.Stat(p); err == nil {
				return errors.New("目标文件已存在；确认覆盖请加 -force")
			}
		}
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*private), 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*public), 0755); err != nil {
		return err
	}
	seed := key.Seed()
	if err := os.WriteFile(*private, []byte(base64.StdEncoding.EncodeToString(seed)+"\n"), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(*public, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0644); err != nil {
		return err
	}
	fmt.Println("已生成 Ed25519 密钥对。私钥请自行备份并妥善保管，切勿提交到仓库。")
	return nil
}

func readPrivate(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("无法读取签名私钥文件")
	}
	return release.ParsePrivateKey(string(data))
}

func manifestCmd(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	exe := fs.String("exe", "", "已构建的 Windows x64 安装包")
	version := fs.String("version", "", "客户端版本，如 0.3.1")
	minFnOS := fs.String("min-fnos", "", "最低兼容的飞牛端版本，如 0.3.0")
	notesFile := fs.String("notes-file", "", "中文更新说明文本文件")
	out := fs.String("out", "", "发布目录（默认与安装包同目录）")
	keyFile := fs.String("key", "", "Ed25519 签名私钥文件")
	if fs.Parse(args) != nil || *exe == "" || *version == "" || *minFnOS == "" || *keyFile == "" {
		return errors.New("缺少参数：需要 -exe -version -min-fnos -key，更新说明用 -notes-file")
	}
	if !release.ValidVersion(*version) || !release.ValidVersion(*minFnOS) {
		return errors.New("版本或最低飞牛版本格式错误")
	}
	name := release.FileName(*version)
	if filepath.Base(*exe) != name {
		return fmt.Errorf("安装包文件名应为 %s", name)
	}
	data, err := os.ReadFile(*exe)
	if err != nil {
		return errors.New("无法读取安装包")
	}
	if len(data) == 0 || len(data) > release.MaxPackageSize {
		return errors.New("安装包大小无效")
	}
	if err := release.CheckPEAmd64(data); err != nil {
		return err
	}
	notes := ""
	if *notesFile != "" {
		raw, err := os.ReadFile(*notesFile)
		if err != nil {
			return errors.New("无法读取更新说明文件")
		}
		notes = strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
		if len(notes) > release.MaxNotes || !utf8Valid(notes) {
			return errors.New("更新说明过长或不是有效的 UTF-8 文本")
		}
	}
	if *out == "" {
		*out = filepath.Dir(*exe)
	}
	if err := os.MkdirAll(*out, 0755); err != nil {
		return err
	}
	m := release.Manifest{
		Product: release.Product, Platform: release.Platform, Version: *version, MinFnOS: *minFnOS,
		FileName: name, Size: int64(len(data)), SHA256: release.Digest(data), Notes: notes,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	key, err := readPrivate(*keyFile)
	if err != nil {
		return err
	}
	if _, err := release.ValidateManifest(raw, *version); err != nil {
		return err
	}
	sig, err := release.SignManifest(key, raw)
	if err != nil {
		return err
	}
	if err := write(filepath.Join(*out, "update.json"), raw); err != nil {
		return err
	}
	if err := write(filepath.Join(*out, "update.json.sig"), []byte(sig)); err != nil {
		return err
	}
	sums := release.Digest(data) + "  " + name + "\n" + release.Digest(raw) + "  update.json\n" + release.Digest([]byte(sig)) + "  update.json.sig\n"
	if err := write(filepath.Join(*out, "SHA256SUMS.txt"), []byte(sums)); err != nil {
		return err
	}
	fmt.Printf("已生成签名清单：%s（版本 %s，最低飞牛 %s，%d 字节）\n", filepath.Join(*out, "update.json"), *version, *minFnOS, m.Size)
	return nil
}

func verifyCmd(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	dir := fs.String("dir", "", "发布目录")
	version := fs.String("version", "", "期望客户端版本（留空则从清单读取）")
	pubFile := fs.String("pub", "", "公钥文件（留空使用内置可信公钥）")
	if fs.Parse(args) != nil || *dir == "" {
		return errors.New("请指定 -dir")
	}
	raw, err := os.ReadFile(filepath.Join(*dir, "update.json"))
	if err != nil {
		return errors.New("无法读取 update.json")
	}
	sig, err := os.ReadFile(filepath.Join(*dir, "update.json.sig"))
	if err != nil {
		return errors.New("无法读取 update.json.sig")
	}
	verifier := release.DefaultVerifier()
	if *pubFile != "" {
		text, err := os.ReadFile(*pubFile)
		if err != nil {
			return errors.New("无法读取公钥文件")
		}
		pub, err := release.ParsePublicKey(string(text))
		if err != nil {
			return err
		}
		verifier = release.NewVerifier(pub)
	}
	m, err := verifier.VerifyManifest(raw, string(sig), *version)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(*dir, m.FileName))
	if err != nil {
		return errors.New("发布目录缺少清单指定的安装包")
	}
	if int64(len(data)) != m.Size || release.Digest(data) != m.SHA256 {
		return errors.New("安装包大小或 SHA-256 与签名清单不一致")
	}
	if err := release.CheckPEAmd64(data); err != nil {
		return err
	}
	fmt.Printf("已验证签名清单与安装包：版本 %s，SHA-256 %s\n", m.Version, m.SHA256)
	return nil
}

func write(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == 0 || r == '\uFFFD' {
			return false
		}
	}
	return true
}
