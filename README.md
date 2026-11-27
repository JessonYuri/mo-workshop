# 心灵终结联机版本管家

给固定群友自托管的 Mental Omega 3.3.6 玩法库。玩家选择现有游戏目录和群里约好的 tag，核对预览后同步文件。房主可以组合玩法，处理冲突并发布带时间的 tag。每个 tag 固定已合成的 Git 快照，方便回到以前的对局版本。

- 创作者先「保存改动」，随后发布任意一次保存。可以建新包、更新自己的包，或发布别人的玩法副本供原作者采纳。
- 共享范围包括规则、语言表、标准遭遇战地图及索引和玩法选项。MIX 和核心程序只核对指纹。受影响的共享文件在安装前备份到游戏目录下的 `MO-Version-Local`。
- 使用群访问令牌和玩家昵称，适合互相信任的小组。持有群令牌的人可以以当事人的昵称读写玩法库。

## 创建自己的玩法库

服务端需要 Python 3.11 和 Git。准备一份干净的 MO 3.3.6 安装目录、一份与服务器域名匹配的 TLS 证书及私钥。命令中的路径与域名都是示例，请换成自己的部署值。

```sh
python3 server/init_workshop.py /path/to/clean-game /path/to/workshop-data \
  --server https://mo.example.com:23457 \
  --certificate /path/to/tls.crt --key /path/to/tls.key
python3 server/workshop.py --home /path/to/workshop-data --port 23457
```

初始化会建立 Git 底版和一个原版 tag。如果你已从自己的游戏安装中取得底版规则 INI，可用 `--implicit-rules /path/to/rulesmo.ini`，让基于 MIX 内规则的两个松散规则包也能按配置合并。在群内分发客户端时，把生成的 `workshop-data/player/connection.json` 放在可执行文件同目录。这个文件含群令牌，应和服务器数据、私钥一起留在私有目录。

## 构建客户端

需要 Go 1.23 或更新版本。客户端启动后在本机打开界面，Windows 10/11 x64 使用 Edge，Apple 芯片 Mac 使用 Chrome 或 Edge。

```sh
mkdir -p build
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o build/MO-Workshop.exe .
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o build/mo-workshop .
```

Windows 安装包使用 NSIS 构建。将自己生成的 `connection.json`、`installer/使用说明.txt`、`vendor/LICENSE.txt` 复制到 `build`，然后运行：

```sh
makensis -DOUTPUT="$PWD/build/MO-Workshop-Setup.exe" -DPAYLOAD="$PWD/build" installer/windows.nsi
```

双击安装包后可选管家安装位置。打开管家后，使用「选择游戏目录」选游戏。Mac 版可把二进制、连接配置和 `installer/启动版本管家.command` 放进同一目录。任一平台可调用客户端的 `--check` 参数测试服务连接。

本仓库提供工具源码。游戏本体、已有玩法库、安装包和群连接配置由各组自行准备。第三方 JSZip 许可见 [vendor/LICENSE.txt](vendor/LICENSE.txt)。

## 验证

```sh
python3 -m unittest discover -s server
go test ./...
```
