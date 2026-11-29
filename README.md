# review-service 开发记录

这份记录根据当前源码与 Kratos v3 GORM Gen 模板的差异整理。从创建评价接口开始，依次记录数据库代码生成、评价写入链路和 HTTP、gRPC 服务注册。

## 1. 生成项目和评价接口骨架

准备 Go 1.25.7 或更高版本、Kratos v3 CLI 和 `make`。在新项目的父目录执行以下命令。

```bash
kratos new --repo https://github.com/muouren17/Kratos-Gen-Layout.git --branch main review-service
cd review-service
kratos proto add api/review/v1/review.proto
```

`kratos new` 从模板生成项目骨架，包括 `cmd/review-service/` 下的入口和 Wire 文件，以及 `internal/server/` 下的服务启动代码。`kratos proto add` 再生成 `Review` 服务的五个 RPC 声明及其空消息。[评价接口文件](api/review/v1/review.proto)

## 2. 手写创建评价的接口

在 `review.proto` 的 `package` 声明下面补上 HTTP 注解的依赖。项目模板的 `buf.yaml` 已声明 Google APIs 依赖。[Buf 配置](buf.yaml)

```proto
import "google/api/annotations.proto";
```

在 `service Review` 内替换 `CreateReview` 的声明，将它映射为 `POST /v1/review`。`body: "*"` 把请求体映射到整个 `CreateReviewRequest`。

```proto
rpc CreateReview (CreateReviewRequest) returns (CreateReviewReply) {
  option (google.api.http) = {
    post: "/v1/review"
    body: "*"
  };
}
```

用下面的定义替换两个空消息。请求包含用户和订单 ID、三项评分、评价内容、图片和视频信息，以及匿名标记。响应返回评价 ID。示例沿用源码中的字段名和编号。

```proto
message CreateReviewRequest {
  int64 userID = 1;
  int64 orderID = 2;
  int32 score = 3;
  int32 servicescore = 4;
  int32 expreddscore = 5;
  string content = 6;
  string picInfo = 7;
  string videoIndo = 8;
  bool anonymous = 9;
}

message CreateReviewReply {
  int64 reviewID = 1;
}
```

## 3. 重新生成接口绑定

用 Kratos CLI 可以复现当前仓库的接口绑定。它调用 `protoc` 和生成插件。执行前确保 `protoc` 和 Go 的二进制安装目录在 `PATH` 中。生成插件可通过 `kratos upgrade` 安装。改完 Proto 后，在项目根目录执行以下命令。

```bash
kratos proto client api/review/v1/review.proto
```

项目模板也提供基于 Buf 的 `make api` 来生成这些文件。首次安装 Buf 可以运行 `make init`。

| 自动生成的文件 | 用途 |
| --- | --- |
| `api/review/v1/review.pb.go` | Go 消息类型 |
| `api/review/v1/review_grpc.pb.go` | gRPC 客户端和服务端绑定 |
| `api/review/v1/review_http.pb.go` | Kratos HTTP 路由注册和客户端绑定 |
| `openapi.yaml` | HTTP 接口描述 |

生成后，可以在 `review.pb.go` 中看到新增字段，并在 `openapi.yaml` 中看到 `/v1/review`。

## 4. 生成评价服务骨架

```bash
kratos proto server api/review/v1/review.proto --target-dir=internal/service
go test ./...
```

Kratos CLI 生成的 `ReviewService` 嵌入 `UnimplementedReviewServer`，起初五个方法都返回空响应。这个文件是后续手写服务逻辑的起点。[评价服务文件](internal/service/review.go)

## 5. 填写本地 MySQL 连接配置

首次配置时，在项目根目录执行以下命令，从模板创建本地配置。

```bash
cp -n configs/example/config.yaml configs/config.yaml
```

然后在 `configs/config.yaml` 中将 `data.database.source` 的占位值换成本地 MySQL 连接信息。代码生成器和服务都读取这份配置，Git 和 Docker 构建上下文都会忽略它。[配置模板](configs/example/config.yaml)

## 6. 从数据库生成模型和查询代码

新增 `cmd/gen/generate.go`。它通过 `-conf` 读取 `conf.Bootstrap`，用 `connectDB` 根据 `data.database.driver` 打开 MySQL 或 SQLite，然后让 GORM Gen 读取指定数据表。依赖 `gorm.io/driver/sqlite` 的当前版本是 `v1.6.0`。[生成器源码](cmd/gen/generate.go)

生成器的核心配置如下。`WithDefaultQuery` 让生成包提供全局查询对象 `Q`，`WithQueryInterface` 生成查询接口，`FieldNullable` 让可空字段用指针表示。

```go
g := gen.NewGenerator(gen.Config{
    OutPath:       "../../internal/data/query",
    Mode:          gen.WithDefaultQuery | gen.WithQueryInterface,
    FieldNullable: true,
})
g.UseDB(connectDB(bc.Data.Database))
g.ApplyBasic(
    g.GenerateModel("review_info"),
    g.GenerateModel("review_appeal_info "),
    g.GenerateModel("review_reply_info"),
)
g.Execute()
```

运行前需要准备已有的评价表、商家申诉表和商家回复表。仓库目前缺少建表 SQL，可通过生成的模型查看字段和列名。源码中的申诉表名 `review_appeal_info ` 带尾部空格，运行前按实际表名核对 `GenerateModel` 的参数。[存储模型目录](internal/data/model/)

从项目根目录执行下面的命令。进入 `cmd/gen` 是为了让相对输出路径指向项目的 `internal/data/query`。

```bash
go get gorm.io/driver/sqlite@v1.6.0
(cd cmd/gen && go run . -conf ../../configs)
```

`internal/data/model/` 和 `internal/data/query/` 下的 `.gen.go` 文件，以及查询入口 `query/gen.go`，均由 GORM Gen 生成。模板的 `make gen-db` 使用 `tools/gen` 读取 `models.Models`，当前列表为空。本步骤的数据库反向生成入口是 `cmd/gen`。[查询入口](internal/data/query/gen.go)

## 7. 接入 GORM 查询和评价仓储

修改 `internal/data/data.go`，把连接数据库的工作提到 `NewDB`。`NewData` 接收 `*gorm.DB` 和日志对象，调用 `query.SetDefault(db)`，把 `query.Q` 放到共享的 `Data.Query` 中。当前服务的 `NewData` 检查驱动为 `mysql`，清理函数会记录日志。[数据层初始化](internal/data/data.go)

在 `internal/biz/review.go` 定义 `ReviewRepo` 和 `ReviewUsecase`。用例接收仓储接口，`CreateReview` 把评价交给 `repo.SaveReview`。当前接口以生成的 `*model.ReviewInfo` 作为参数和返回值。[评价用例](internal/biz/review.go)

```go
type ReviewRepo interface {
    SaveReview(context.Context, *model.ReviewInfo) (*model.ReviewInfo, error)
}
```

在 `internal/data/review.go` 实现接口。`NewReviewRepo` 接收共享的 `*Data`，返回 `biz.ReviewRepo`。`WithContext(ctx)` 把当前请求的上下文传给 GORM，`Save` 的错误随模型一起返回。[评价仓储](internal/data/review.go)

```go
func (r *reviewRepo) SaveReview(ctx context.Context, review *model.ReviewInfo) (*model.ReviewInfo, error) {
    err := r.data.Query.ReviewInfo.WithContext(ctx).Save(review)
    return review, err
}
```

## 8. 把创建评价请求接到用例

修改生成的 `internal/service/review.go`，让 `ReviewService` 持有 `*biz.ReviewUsecase`，由 `NewReviewService(uc)` 注入。在 `CreateReview` 中调用用例，并把模型的 `ReviewID` 写入 Proto 响应。[评价服务文件](internal/service/review.go)

```go
func (s *ReviewService) CreateReview(ctx context.Context, req *pb.CreateReviewRequest) (*pb.CreateReviewReply, error) {
    reviewinfo, _ := s.uc.CreateReview(ctx, &model.ReviewInfo{})
    return &pb.CreateReviewReply{ReviewID: reviewinfo.ReviewID}, nil
}
```

这段实现目前用于接通调用链，传入的是空模型，保存错误被 `_` 丢弃。请求字段映射、评价 ID 生成和保存错误处理都待补齐。当前 `service` 和 `biz` 直接引用了 `data/model`，这是尚待调整的分层边界。仓库约定由 `biz` 定义领域对象，`data` 负责它与存储模型之间的转换。[分层约定](AGENTS.md)

## 9. 注册服务并生成 Wire 注入代码

修改 `NewHTTPServer` 和 `NewGRPCServer`，让它们接收 `*service.ReviewService`。各自创建服务器后，调用生成的 `RegisterReviewHTTPServer` 或 `RegisterReviewServer` 注册评价服务。[HTTP 注册](internal/server/http.go) · [gRPC 注册](internal/server/grpc.go)

把 `NewDB`、`NewData`、`NewReviewRepo` 加入 `data.ProviderSet`，再分别把 `NewReviewUsecase` 和 `NewReviewService` 加入 `biz.ProviderSet` 和 `service.ProviderSet`。[数据层](internal/data/data.go) · [业务层](internal/biz/biz.go) · [服务层](internal/service/service.go)

手动修改 `cmd/review-service/wire.go`，让 `wireApp` 接收 `*conf.Data`，组合各层的 provider。修改 `main.go`，传入 `bc.Data`，处理初始化错误并用 `defer cleanup()` 注册清理。[Wire 入口](cmd/review-service/wire.go) · [主程序](cmd/review-service/main.go)

```go
func wireApp(*conf.Server, *conf.Data, *slog.Logger) (*kratos.App, func(), error) {
    panic(wire.Build(server.ProviderSet, data.ProviderSet, biz.ProviderSet, service.ProviderSet, newApp))
}
```

在项目根目录执行 `make generate`，Wire 会生成 `cmd/review-service/wire_gen.go`，随后 `go mod tidy` 同步依赖。生成后的初始化顺序是 `DB → Data → ReviewRepo → ReviewUsecase → ReviewService → HTTP/gRPC → Kratos App`。[生成的注入代码](cmd/review-service/wire_gen.go)

```bash
make generate
go build ./...
```

目前 `go build ./...` 可通过。`go test ./...` 会检查 `ReviewUsecase.CreateReview` 中的 `slog.DebugContext` 调用，该调用使用了 `%v` 占位符式的参数，触发了日志键值检查。[日志调用](internal/biz/review.go)
