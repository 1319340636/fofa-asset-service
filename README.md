# 网络资产管理服务

使用 Go 标准库 `net/http` 实现的内存资产管理 API，无第三方 Go 依赖，无需数据库。监听 `0.0.0.0:8080`。

## 本地运行

需要 Go 1.23 或更新版本，在项目目录执行：

```bash
go run .
```

也可构建后执行 `go build -o asset-service .`（Windows 可使用 `go build -o asset-service.exe .`）。Ctrl+C 停止。所有资产仅存于当前进程内存，服务重启后数据清空，ID 从 1 开始。

## Docker Compose

需要运行中的 Docker Engine 和 Docker Compose v2。确保宿主机 8080 端口可用：

```bash
docker compose up -d --build
docker compose ps
curl http://localhost:8080/health
docker compose down
```

Compose 将宿主机 8080 映射至容器 8080，通过容器内 Alpine 自带的 BusyBox `wget` 每 5 秒检查 `/health`。启动后可执行 `docker compose up -d --build --wait` 等待健康检查通过。镜像采用多阶段构建、静态 Go 二进制和非 root 用户。

## API

JSON 响应的 `Content-Type` 为 `application/json`。所有 JSON 错误响应格式为 `{"error":"非空错误说明"}`。

| 方法 | 路径 | 成功响应 | 错误响应 |
| --- | --- | --- | --- |
| POST | `/api/assets` | 201，完整资产对象 | 400 参数错误；409 IP 与端口重复 |
| GET | `/api/assets` | 200，按 ID 升序的数组；空集合为 `[]` | — |
| GET | `/api/assets/{id}` | 200，完整资产对象 | 400 非法 ID；404 资产不存在 |
| DELETE | `/api/assets/{id}` | 204，响应体为空 | 400 非法 ID；404 资产不存在 |
| GET | `/health` | 200，`{"status":"ok"}` | — |

创建请求包含 `ip`（字符串）、`port`（整数）、`service`（字符串）：

```bash
curl -i -X POST http://localhost:8080/api/assets -H 'Content-Type: application/json' -d '{"ip":"192.168.1.100","port":443,"service":"https"}'
curl http://localhost:8080/api/assets
curl http://localhost:8080/api/assets/1
curl -i -X DELETE http://localhost:8080/api/assets/1
curl -i http://localhost:8080/api/assets/1
```

上述示例使用 Bash 引号规则。在 Windows PowerShell 中，可以使用：

```powershell
$body = @{ ip = '192.168.1.100'; port = 443; service = 'https' } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri http://localhost:8080/api/assets -ContentType 'application/json' -Body $body
Invoke-RestMethod http://localhost:8080/api/assets
Invoke-RestMethod http://localhost:8080/api/assets/1
Invoke-WebRequest -Method Delete -Uri http://localhost:8080/api/assets/1
Invoke-RestMethod http://localhost:8080/health
```

创建成功示例（时间由服务实际生成）：

```json
{"id":1,"ip":"192.168.1.100","port":443,"service":"https","created_at":"2026-12-21T08:30:00Z"}
```

校验规则：

- 支持 IPv4、IPv6，使用 `net/netip` 校验并规范化存储。IPv6 等价写法以及 IPv4 映射地址使用同一个重复键；不接受主机名或带 zone 的地址。
- 端口范围为 1–65535，service 去除首尾空白后必须非空，并保存去除空白后的值。
- 拒绝空请求体、格式错误、字段类型错误、未知字段和多个 JSON 值；请求体上限为 1 MiB，超限返回 400。
- ID 为十进制数字组成的正 int64，超出范围返回 400。ID 递增生成，删除后不复用。
- `created_at` 使用 UTC 的 RFC3339 格式；`Z` 表示 UTC 时区。
- 删除同步移除重复索引，允许再次创建相同 IP 和端口。

## 测试与验收

```bash
go test ./...
go test -race ./...
go vet ./...
```

`-race` 需要 CGO 和受 Go 支持的 C 编译工具链；普通测试及服务运行无需 C 编译器。

也可在带有 C 编译器的 Go 容器中执行竞态检测（以下为 Bash 命令）：

```bash
docker run --rm --mount "type=bind,source=$(pwd),target=/src,readonly" --workdir /src golang:1.23 go test -race ./...
```

测试覆盖创建、空列表、排序、详情、删除、删除后查询、重新创建、IPv4/IPv6、边界端口、输入错误、ID 错误及健康检查。并发测试通过真实 HTTP 连接提交 100 个创建请求，验证数量和 ID 唯一性；随后混合执行删除、重建、列表和详情查询。另有同一资产 100 次并发创建测试，验证只有一次成功。

完整验收命令：

```bash
go test ./...
docker compose up -d --build --wait
curl http://localhost:8080/health
docker compose down
```

## 代码结构与同步

- `main.go`：启动 HTTP 服务，配置请求超时。
- `handlers.go`：路由、参数校验、统一 JSON 响应。
- `store.go`：资产结构及内存存储；`map[int64]Asset` 保存资产，`map[netip.AddrPort]int64` 维护重复索引。
- `handlers_test.go`：接口及并发测试，每个测试使用独立存储。

使用 `sync.RWMutex` 保护两个 map 和 ID 计数器。创建时在同一写锁内完成重复检查、ID 分配和写入；删除时在同一写锁内清理资产及索引。查询使用读锁，列表复制快照后排序。

## 本次实际验证

- Windows Go 1.27.3：`go test ./...`、`go vet ./...` 通过，`go test -cover ./...` 覆盖率为 97.0%。
- WSL Ubuntu2604 Docker 中的 Go 1.23：`go test -race ./...` 通过。
- WSL 中执行 `docker compose up -d --build --wait` 成功，容器状态为 `healthy`，`curl http://localhost:8080/health` 返回 `{"status":"ok"}`。
- 从 WSL 绕过环境代理直接请求容器映射端口：创建 201、详情 200、重复创建 409、删除 204 且响应体为空、删除后查询 404、空列表 `[]`，全部通过。
- 验收结束执行 `docker compose down` 清理容器及 Compose 网络。

当前机器的 Docker 位于 WSL，在 Windows PowerShell 中可先进入对应发行版后运行 Docker 命令：

```powershell
wsl -d Ubuntu2604
```

然后在 WSL 中执行 `cd /mnt/c/Users/86155/Desktop/FOFA`，运行上面的 Compose 和 curl 命令。服务也可直接使用 Windows 的 `go run .` 启动。
