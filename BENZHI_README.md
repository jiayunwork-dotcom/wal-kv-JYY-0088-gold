# 项目一句话：带预写日志（WAL）与快照的可嵌入键值存储

`wal-kv` 是一个纯标准库实现的单进程键值存储库，外加一个薄命令行入口。输入是字节键值对，
输出是查询到的值、按键升序的键值流，以及磁盘上的产物（编号 WAL 段目录 + 一个快照文件）。
每次写入先追加到 WAL 再更新内存 map；重启时先加载最新快照、再回放快照之后的 WAL 记录来
重建状态。记录与快照体都带 CRC32 校验，文件被截断或损坏时返回明确错误而不是静默接受。

三个内部包：

- `internal/wal` —— append-only 记录日志：`[crc32][len][payload]` 分帧、CRC 校验、流式读取、
  按大小轮转段文件、损坏检测。
- `internal/snapshot` —— 用 `encoding/gob` 序列化整张 map 并附尾部 CRC32，经临时文件 + rename
  原子落盘，读回时先验校验和。
- `internal/engine` —— 存储引擎本体：加载快照、回放 WAL，提供 `Put` / `Get` / `Delete` /
  `Iterate` / `Compact` / `Close`。

## 构建 / 运行 / 测试

```text
go build ./...                                   # 编译
go test ./...                                    # 全部测试
go vet ./...                                     # 静态检查
go run . --db /tmp/mydb put alpha 1              # 写一个键
go run . --db /tmp/mydb get alpha                # 读回
go run . --db /tmp/mydb list                     # 按键排序输出全部
go run . --db /tmp/mydb compact                  # 写快照并截断 WAL
go run ./example/demo                            # 离线端到端样例
```

全部依赖标准库，无需联网。

## 评测镜像

本目录评测专用文件（勿覆盖项目自带 Dockerfile/README）：

- `benzhi.Dockerfile`
- `build_benzhi_docker.sh`
- `BENZHI_README.md`（本文件）

两种架构都要构建并进容器验证：

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh <image-name> linux/arm64
./build_benzhi_docker.sh <image-name> linux/amd64
docker run -it <image-name>:latest
```
