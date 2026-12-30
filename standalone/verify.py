"""只读核对本机生成的独立版 FPK 与配套 Windows 客户端，始终在内存中读包。"""

import hashlib
import io
import json
import re
from pathlib import Path
import tarfile


def check(ok, message):
    if not ok:
        raise SystemExit("核对失败，" + message)


def read(archive, name):
    members = [m for m in archive if m.name == name]
    check(len(members) == 1 and members[0].isfile(), "缺失或重复的文件 " + name)
    with archive.extractfile(members[0]) as stream:
        return stream.read()


def manifest(text):
    return {k.strip(): v.strip().strip('"') for k, v in
            (line.split("=", 1) for line in text.splitlines() if "=" in line)}


def main():
    here = Path(__file__).resolve().parent
    dist = here.parent / "dist"
    release = manifest((here / "package/manifest").read_text("utf-8"))
    package = dist / ("fngateway-" + release["version"] + "-x86.fpk")
    windows = dist / "FnGateway.exe"
    meta_path = dist / ("fngateway-" + release["version"] + "-x86.build.json")
    check(meta_path.is_file(), "缺少本次构建元数据 " + meta_path.name + "，请先运行 build-gateway.ps1")
    meta = json.loads(meta_path.read_text("utf-8"))
    check(meta.get("fnosVersion") == release["version"], "构建元数据中的飞牛版本与清单不一致")
    builtin_version = meta.get("builtinClientVersion", "")
    check(re.fullmatch(r"[0-9]{1,4}(\.[0-9]{1,4}){2}(-[0-9]{1,4})?", builtin_version) is not None,
          "构建元数据中的内置客户端版本无效")
    builtin_name = "FnGateway-%s-windows-x64.exe" % builtin_version
    check(meta.get("builtinClientName") == builtin_name, "内置客户端名称与版本不一致")
    check(meta.get("builtinClientSHA256", "").lower() == meta.get("builtinClientSHA256")
          and re.fullmatch(r"[0-9a-f]{64}", meta.get("builtinClientSHA256", "")) is not None,
          "内置客户端摘要格式无效")
    with tarfile.open(package) as outer:
        actual = manifest(read(outer, "manifest").decode())
        check(all(actual.get(k) == v for k, v in release.items()), "清单与模板不符")
        check(actual["appname"] == "fngateway" and actual["desktop_applaunchname"] == "fngateway.main",
              "飞牛应用标识不符")
        check(actual.get("maintainer") == actual.get("distributor") == "Rain",
              "开发者或发布者署名不符")
        check(actual.get("display_name") == "Fn统一网关" and
              all(word in actual.get("desc", "") for word in
                  ("FN Connect", "HTTP", "WebSocket", "TCP", "按账号分享", "开始使用")),
              "应用名称或介绍不完整")
        script = read(outer, "cmd/main")
        check(script.startswith(b"#!/bin/bash\n") and b"\r" not in script and
              b'"$bin" --gateway --socket "$sock" --data "$TRIM_PKGVAR/ports"' in script
              and b"fngitlink" not in script, "启动脚本或数据目录不符")
        check(b"export FNGATEWAY_OWNER" in script, "启动脚本没有指定全局设置管理账号")
        for step in ("install", "upgrade"):
            item = json.loads(read(outer, "wizard/" + step))[0]["items"][0]
            check(item["field"] == "wizard_gateway_owner" and item["rules"][0]["required"],
                  "安装或升级向导缺少账号字段")
            callback = read(outer, "cmd/" + step + "_callback")
            check(b"wizard_gateway_owner" in callback and b"gateway-owner" in callback and
                  b"\r" not in callback, "安装回调不完整")
        rights = json.loads(read(outer, "config/privilege"))
        check(rights["defaults"]["run-as"] == "package" and
              rights["username"] == rights["groupname"] == "fngateway", "包用户不符")
        check(json.loads(read(outer, "config/resource")) == {}, "存在额外资源申请")
        data = read(outer, "app.tgz")
        marks = [read(outer, name) for name in ("ICON.PNG", "ICON_256.PNG")]
    with tarfile.open(fileobj=io.BytesIO(data)) as app:
        allowed = {"fngateway", "helpers/FnGateway.exe", "ui/config",
                   "ui/images/icon_64.png", "ui/images/icon_256.png",
                   "config/privilege", "config/resource"}
        check(all(m.isdir() or m.isfile() and m.name in allowed for m in app),
              "应用目录中存在其他文件")
        ui = json.loads(read(app, "ui/config"))[".url"]["fngateway.main"]
        check(ui["gatewaySocket"] == "app.sock" and ui["gatewayPrefix"] == "/app/fngateway"
              and ui["url"] == "/app/fngateway/" and ui["type"] == "iframe" and ui["allUsers"] is True, "桌面入口不符")
        check(marks == [read(app, "ui/images/icon_%d.png" % size) for size in (64, 256)], "桌面图标不符")
        elf = read(app, "fngateway")
        check(elf.startswith(b"\x7fELF\x02\x01") and elf[18:20] == b"\x3e\x00", "需要 Linux x86-64 程序")
        exe = read(app, "helpers/FnGateway.exe")
        offset = int.from_bytes(exe[60:64], "little")
        check(exe[:2] == b"MZ" and exe[offset:offset+6] == b"PE\x00\x00\x64\x86", "需要 Windows x64 程序")
        check(len(exe) == meta.get("builtinClientSize"), "内置客户端字节数与构建元数据不一致")
        check(hashlib.sha256(exe).hexdigest() == meta["builtinClientSHA256"], "内置客户端与指定的内置包不一致")
    builtin_source = Path(meta.get("builtinClientSource", ""))
    check(builtin_source.is_file(), "找不到指定的内置客户端文件 " + str(builtin_source))
    check(hashlib.sha256(builtin_source.read_bytes()).hexdigest() == meta["builtinClientSHA256"],
          "指定的内置客户端文件与构建元数据不一致")
    check(windows.is_file() and hashlib.sha256(windows.read_bytes()).hexdigest() == meta["builtinClientSHA256"],
          "dist/FnGateway.exe 不是本次内置客户端；单独构建的新版不会影响内置包校验")
    print("已核对应用清单、Rain 署名和介绍、账号向导、启动脚本、权限、桌面入口、图标、处理器架构及内置客户端")
    print("内置 Windows 客户端版本 " + builtin_version + "，与飞牛端版本 " + release["version"] + " 分别记录")
    for path in (package, windows):
        print(hashlib.sha256(path.read_bytes()).hexdigest(), path.name)


if __name__ == "__main__":
    main()