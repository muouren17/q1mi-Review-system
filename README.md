# review-service 开发记录

这份记录根据当前源码与 Kratos v3 GORM Gen 模板的差异整理。从创建评价接口开始，记录数据库代码生成、HTTP 和 gRPC 接入、评价写入与校验、Consul 注册、商家申诉与审核，以及评价分页、缓存和可见性核验。

## 当前接口与构建

本服务从 [`api/review/v1`](api/review/v1) 导入自己的评价接口。`make api` 读取本地 Proto，生成 Go 绑定和 `openapi.yaml`。`make config` 生成内部配置绑定。

调用其他服务时，从 [evaluation-apis](https://github.com/muouren17/evaluation-apis) 子模块导入对应的 Go 包。使用前运行 `git submodule update --init --recursive`，并确认 GitHub 凭据能读取该仓库。

对外发布接口变更时，把本地 Proto 的改动同步到共享仓库对应目录，保留共享仓库的 `go_package`。在共享仓库运行 `buf generate` 并推送，再由调用方更新子模块提交。

## 1. 生成项目和评价接口骨架

准备 Go 1.26 或更高版本、Kratos v3 CLI 和 `make`。在新项目的父目录执行以下命令。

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

初版接口绑定用 Kratos CLI 生成。它调用 `protoc` 和生成插件。执行前确保 `protoc` 和 Go 的二进制安装目录在 `PATH` 中。生成插件可通过 `kratos upgrade` 安装。改完初版 Proto 后，在项目根目录执行以下命令。

```bash
kratos proto client api/review/v1/review.proto
```

第 12 节接入 Protovalidate 后，用项目模板的 `make api` 生成这些文件。首次安装 Buf 可以运行 `make init`。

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

从仓库检出项目后，在项目根目录复制示例来创建本地配置。通过 `kratos new` 新建项目时，可以直接编辑脚手架创建的 `configs/config.yaml`。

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
    g.GenerateModel("review_appeal_info"),
    g.GenerateModel("review_reply_info"),
)
g.Execute()
```

运行前需要准备已有的评价表、商家申诉表和商家回复表。仓库目前缺少建表 SQL，可通过生成的模型查看字段和列名。[存储模型目录](internal/data/model/)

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

这一阶段用空模型接通调用链，保存错误由 `_` 丢弃。第 10、11 节接着补上 ID 生成、订单查重和请求字段映射。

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

## 10. 接入 Snowflake 评价 ID

在项目根目录添加 Snowflake 依赖。[Go 依赖](go.mod)

```bash
go get github.com/bwmarrin/snowflake@v0.3.0
```

编写 `pkg/snowflake/snowflake.go`。`Init` 检查起始日期和机器号，按 `YYYY-MM-DD` 解析日期，把它转换成毫秒时间戳后设为 `sf.Epoch`，再用 `sf.NewNode` 创建节点。`GenID` 调用 `node.Generate().Int64()` 返回评价 ID。当前实现接受 `1` 到 `1023` 的机器号，多实例运行时为每个实例配置不同的机器号。[Snowflake 封装](pkg/snowflake/snowflake.go)

在 `internal/conf/conf.proto` 的 `Bootstrap` 中加入 `Snowflake snowflake = 3;`，再新增下面的消息。运行 `make config`，由 Buf 调用 `protoc-gen-go` 重新生成 `internal/conf/conf.pb.go`。[配置定义](internal/conf/conf.proto) · [生成的配置类型](internal/conf/conf.pb.go)

```proto
message Snowflake {
  string start_time = 1;
  int64 machine_id = 2;
}
```

```bash
make config
```

在本地 `configs/config.yaml` 中加入与 `server`、`data` 同级的 `snowflake` 配置。下面的日期和机器号是本地运行示例。

```yaml
snowflake:
  start_time: "2026-11-30"
  machine_id: 1
```

修改 `cmd/review-service/main.go`。在 `c.Scan(&bc)` 之后、`wireApp` 之前初始化 Snowflake 节点，让业务层处理请求时可以直接调用 `GenID`。配置无效时，启动会报错。[启动入口](cmd/review-service/main.go)

```go
if err := snowflake.Init(bc.Snowflake.GetStartTime(), bc.Snowflake.GetMachineId()); err != nil {
    panic(err)
}
```

## 11. 映射创建请求并按订单查重

在 `biz.ReviewRepo` 中新增 `GetReviewByOrderID(context.Context, int64) ([]*model.ReviewInfo, error)`。在 `internal/data/review.go` 中实现它，使用 GORM Gen 生成的 `OrderID` 查询字段筛选 `review_info`。[仓储接口](internal/biz/review.go) · [仓储实现](internal/data/review.go)

```go
func (r *reviewRepo) GetReviewByOrderID(ctx context.Context, orderID int64) ([]*model.ReviewInfo, error) {
    return r.data.Query.ReviewInfo.WithContext(ctx).
        Where(r.data.Query.ReviewInfo.OrderID.Eq(orderID)).
        Find()
}
```

用例创建评价前先用 `review.OrderID` 查询。查询失败时返回内部错误，已有记录时返回订单已评价的错误。通过查重后调用 `snowflake.GenID()` 填写 `review.ReviewID`，再调用 `repo.SaveReview(ctx, review)` 写入。订单和商品快照的查询目前留在注释里。[创建评价用例](internal/biz/review.go)

更新第 8 节的 `CreateReview`，把请求中的用户、订单、评分、内容及媒体信息填入 `model.ReviewInfo`。初版 Proto 中的 `servicescore`、`expreddscore`、`videoIndo` 分别映射到存储模型的 `ServiceScore`、`ExpressScore`、`VideoInfo`。`anonymous` 从布尔值转为 `0` 或 `1`，构造模型时把 `Status` 设为 `0`。成功时将保存结果的 `ReviewID` 放入响应。[请求转换](internal/service/review.go)

这一阶段的 `service` 和 `biz` 直接使用 `data/model` 中的生成模型。按仓库的分层约定，领域对象由 `biz` 定义，存储模型转换由 `data` 承担。[分层约定](AGENTS.md)

## 12. 用 Protovalidate 校验创建评价请求

在 `buf.yaml` 的 `deps` 中追加 `buf.build/bufbuild/protovalidate`。在 `review.proto` 导入 `buf/validate/validate.proto`，然后给 `CreateReviewRequest` 的以下字段加校验注解。用户和订单 ID 必须大于 `0`，三项评分只接受 `1` 到 `5`，评价内容长度为 `8` 到 `255`。[Buf 依赖](buf.yaml) · [请求定义](api/review/v1/review.proto)

```proto
int64 userID = 1 [(buf.validate.field).int64 = {gt: 0}];
int64 orderID = 2 [(buf.validate.field).int64 = {gt: 0}];
int32 score = 3 [(buf.validate.field).int32 = {in: [1, 2, 3, 4, 5]}];
int32 servicescore = 4 [(buf.validate.field).int32 = {in: [1, 2, 3, 4, 5]}];
int32 expressscore = 5 [(buf.validate.field).int32 = {in: [1, 2, 3, 4, 5]}];
string content = 6 [(buf.validate.field).string = {min_len: 8, max_len: 255}];
```

物流评分由 `expreddscore` 改为 `expressscore`，沿用字段编号 `5`。HTTP JSON 请求使用 `expressscore`，服务层对应取 `req.Expressscore`，再写入模型的 `ExpressScore`。验证 HTTP 时，`userID` 和 `orderID` 用 JSON 数字传入，例如 `"orderID": 42`。[服务层字段映射](internal/service/review.go)

从脚手架复现时，在加入 Proto 依赖后执行以下命令。`buf dep update` 生成依赖锁文件 `buf.lock`，`make api` 根据 Proto 更新接口绑定和 OpenAPI。Go 运行时使用 `buf.build/go/protovalidate` 校验这些规则。[生成的依赖锁](buf.lock) · [生成的 API 描述](openapi.yaml)

```bash
buf dep update
make api
go get buf.build/go/protovalidate@v1.3.0
```

手写 `internal/server/validate.go`。由 Kratos 的 `validate.Validator` 包装 `protovalidate.Validate`，在请求进入 handler 前校验 Proto 消息。[校验中间件](internal/server/validate.go)

```go
func requestValidator() middleware.Middleware {
    return validate.Validator(func(value any) error {
        message, ok := value.(proto.Message)
        if !ok {
            return nil
        }
        return protovalidate.Validate(message)
    })
}
```

在 `NewHTTPServer` 和 `NewGRPCServer` 的中间件列表中，将 `requestValidator()` 加在 `recovery.Recovery()` 后面。校验失败时，HTTP 返回 `400` 和 `VALIDATOR`，gRPC 返回 `InvalidArgument`。[HTTP 接入](internal/server/http.go) · [gRPC 接入](internal/server/grpc.go)

## 13. 返回明确的创建评价错误

手写 `api/review/v1/error_reason.proto`，在 `api.review.v1` 包中定义以下枚举。运行 `make api` 会生成 `error_reason.pb.go`。当前业务层把同名字符串传给 Kratos 错误构造函数。[错误原因定义](api/review/v1/error_reason.proto) · [生成的错误枚举](api/review/v1/error_reason.pb.go)

```proto
enum ErrorReason {
  ERROR_REASON_UNSPECIFIED = 0;
  REVIEW_ALREADY_EXISTS = 1;
  REVIEW_STORAGE_FAILED = 2;
}
```

在 `ReviewUsecase.CreateReview` 中使用 Kratos 的 `errors` 包。订单查询失败时返回 `errors.InternalServer("REVIEW_STORAGE_FAILED", "数据库存储失败")`，查到已有评价时返回 `errors.BadRequest("REVIEW_ALREADY_EXISTS", "该订单已评价")`。日志调用简化为 `uc.logger.DebugContext(ctx, "[biz] CreateReview")`，解决了之前 `go test` 的日志参数检查错误。[创建评价用例](internal/biz/review.go)

在 `ReviewService.CreateReview` 调用用例后先检查 `err`。这样即使业务层返回 `nil, err`，服务层也能直接返回错误。读取 `ReviewID` 的操作放在成功分支，修复了重复评价时的空指针。[服务层返回逻辑](internal/service/review.go)

```go
if err != nil {
    return nil, err
}
return &pb.CreateReviewReply{ReviewID: reviewinfo.ReviewID}, nil
```

```bash
make api
go mod tidy
go test ./...
```

## 14. 扩展评价接口和 HTTP 路由

在 `review.proto` 中补全 `GetReview`，删除初版的 `ListReview` 以及两个空列表消息，再新增商家回复、审核、申诉和按用户查询的 RPC。四个新增的 POST 路由都使用 `body: "*"` 绑定整个请求体。两个 GET 路由分别从路径读取 `reviewID` 和 `userID`。[接口定义](api/review/v1/review.proto)

| RPC | HTTP 路由 | 此阶段新增的请求字段及校验 | Proto 声明的响应 |
| --- | --- | --- | --- |
| `GetReview` | `GET /v1/review/{reviewID}` | `reviewID` 大于 `0` | `data` 包含一条 `ReviewInfo` |
| `ReplyReview` | `POST /v1/review/reply` | `reviewID`、`storeID` 大于 `0`，`content` 长度为 `2` 到 `200`，可传图片和视频 | `replyID` |
| `AuditReview` | `POST /v1/review/audit` | `reviewID`、`status` 大于 `0`，`opUser` 长度至少为 `2` | `reviewID`、`status` |
| `AppealReview` | `POST /v1/review/appeal` | `reviewID`、`storeID` 大于 `0`，`reason`、`content` 长度为 `2` 到 `200`，可传图片和视频 | `appealID` |
| `AuditAppeal` | `POST /v1/appeal/audit` | `appealID`、`status` 大于 `0`，`opUser` 长度至少为 `2`，`opRemarks` 为可选字段 | `appealID`、`status` |
| `ListReviewByUserID` | `GET /v1/{userID}/reviews` | 路径参数 `userID` | `data` 包含多条 `ReviewInfo` |

详情和列表共用新增的 `ReviewInfo` 消息，它包含评价、用户和订单 ID、三项评分、评价内容、图片、视频及状态。创建评价请求中的 `videoIndo` 也改为 `videoInfo`，沿用字段编号 `8`。更新 `CreateReview` 的字段映射，取 `req.VideoInfo` 写入存储模型。[创建和详情的转换](internal/service/review.go)

手写完 Proto 后执行 `make api`，让生成器更新 Go 消息、gRPC 绑定、Kratos HTTP 绑定和 OpenAPI。新增约束继续由第 12 节的中间件读取。[Go 消息](api/review/v1/review.pb.go) · [gRPC 绑定](api/review/v1/review_grpc.pb.go) · [HTTP 绑定](api/review/v1/review_http.pb.go) · [OpenAPI](openapi.yaml)

```bash
make api
buf build
```

## 15. 查询评价详情并保存商家回复

在 `ReviewRepo` 中加入 `GetReview`、`SaveReply` 和 `GetReviewReply`。`GetReview` 按 `review_info.review_id` 调用 `First()` 取一条评价，经用例传给 service，再转换为 `GetReviewReply.Data`。仓储方法 `GetReviewReply` 按 `review_reply_info.reply_id` 读取一条商家回复。[仓储接口和用例](internal/biz/review.go) · [查询实现](internal/data/review.go) · [详情响应](internal/service/review.go)

在 `internal/biz/param.go` 手写 `ReplyParam`，由 `ReplyReview` 把评价 ID、店铺 ID、内容和媒体信息转换为该参数。`CreateReply` 用 Snowflake 生成 `ReplyID`，构造 `model.ReviewReplyInfo` 并交给仓储，service 从保存结果中读取 `ReplyID` 返回。[回复参数](internal/biz/param.go) · [回复用例](internal/biz/review.go) · [回复响应](internal/service/review.go)

`SaveReply` 先按评价 ID 查原评价。查找失败、`HasReply == 1` 或评价所属店铺与参数中的 `StoreID` 不一致时，直接返回错误。通过这些检查后，用 GORM Gen 的 `Query.Transaction` 将两次写入放在同一事务里。[回复事务](internal/data/review.go)

1. 在 `review_reply_info` 中保存回复。
2. 将对应评价的 `has_reply` 更新为 `1`。任一步返回错误都会回滚事务。

## 16. 接入审核、申诉和用户列表的接口声明

在 `internal/biz/param.go` 定义 `AuditParam`、`AppealParam` 和 `AuditAppealParam`，并在 `ReviewRepo` 和用例中增加审核、申诉、审核申诉和用户列表的方法。用户列表的仓储签名预留了 `offset`、`limit`。这些参数类型和方法均为手写。[业务参数](internal/biz/param.go) · [仓储接口和用例](internal/biz/review.go)

| 接口 | service 层在占位阶段的实现 |
| --- | --- |
| `AuditReview` | 从请求提取 `ReviewID`、`OpUser`、`Status` 并调用用例。成功分支只填 `ReviewID`。 |
| `AppealReview` | 将申诉请求转换为 `AppealParam` 并调用用例。成功分支返回空响应。 |
| `AuditAppeal` | 直接返回空响应，`AuditAppealParam` 是空结构体。 |
| `ListReviewByUserID` | 用例调用留在注释中，handler 直接返回空列表响应。 |

最初四个仓储方法只有声明，编译时会报 `missing function body`。随后为 `AuditReview`、`AppealReview` 和 `AuditAppeal` 加入 `return nil`，为 `ListReviewByUserID` 加入 `return nil, nil`，使项目恢复编译。第 20、21 节补上申诉写入和申诉审核，第 22 节实现用户列表。`AuditReview` 的仓储方法目前仍是占位实现。[仓储方法](internal/data/review.go) · [handler 进度](internal/service/review.go)

## 17. 接入 Consul 服务注册

在项目根目录添加 Kratos 的 Consul 注册插件和 Consul Go 客户端。此阶段的 `go.mod` 将 Go 版本更新为 `1.26`。[依赖版本](go.mod)

```bash
go get github.com/go-kratos/kratos/contrib/registry/consul/v3@v3.0.0-20261123032133-56cfd65deee9 \
  github.com/hashicorp/consul/api@v1.34.2
```

在 `internal/conf/conf.proto` 手写 `Registry`，为 Consul 提供地址和协议配置。[配置定义](internal/conf/conf.proto)

```proto
message Registry {
  message Consul {
    string address = 1;
    string scheme = 2;
  }
  Consul consul = 1;
}
```

在 `main.go` 中用 `c.Scan(&rc)` 单独读取 `conf.Registry`，再把 `&rc` 传给 `wireApp`。因此本地 `configs/config.yaml` 的 `consul` 配置与 `server`、`data`、`snowflake` 同级。下面使用本机 Consul Agent 的地址。[启动入口](cmd/review-service/main.go)

```yaml
consul:
  address: "127.0.0.1:8500"
  scheme: http
```

在 `internal/server/grpc.go` 手写 `NewRegistrar`。从 `consulapi.DefaultConfig()` 取得客户端配置，使用配置文件中的非空 `address` 和 `scheme` 覆盖对应值，再用 `consulapi.NewClient` 创建客户端。成功后返回 `consul.New(client, consul.WithHealthCheck(true))`，注册时为服务端点提交 TCP 健康检查。[注册器实现](internal/server/grpc.go)

把 `NewRegistrar` 加入 `server.ProviderSet`，然后更新手写的 Wire 入口和 `newApp`。[ProviderSet](internal/server/server.go) · [Wire 入口](cmd/review-service/wire.go) · [应用构造](cmd/review-service/main.go)

1. `wireApp` 增加 `*conf.Registry` 参数，`main.go` 调用 `wireApp(bc.Server, &rc, bc.Data, logger)`。
2. `newApp` 接收 `registry.Registrar`，将 `kratos.Registrar(r)` 加入应用选项，返回 `(*kratos.App, error)`。
3. `main.go` 将服务名称默认为 `review.service`，版本默认为 `v0.1`。Kratos 在启动时提交 HTTP 和 gRPC 端点，正常停止时注销实例。

执行 `make config` 生成 `internal/conf/conf.pb.go`，再执行 `make generate` 更新 `cmd/review-service/wire_gen.go` 和 Go 依赖。生成的注入代码会先构造注册器，再传给 `newApp`。[生成的配置类型](internal/conf/conf.pb.go) · [生成的注入代码](cmd/review-service/wire_gen.go)

```bash
make config
make generate
go test ./...
```

MySQL 和 Consul Agent 就绪后，使用本地配置启动服务。运行当前版本时还需按第 23 节填写 Elasticsearch 地址。另开终端查询示例地址的 Consul Agent，确认返回的服务列表中有 `review.service`。

```bash
go run ./cmd/review-service -conf ./configs/config.yaml
```

```bash
curl -fsS http://127.0.0.1:8500/v1/agent/services
```

## 18. 接入共享 API 子模块

从脚手架新建项目并初始化 Git 后，执行下面的命令，将共享接口仓库登记在 `third_party/evaluation-apis`。Git 会写入 `.gitmodules` 并记录子模块提交。[子模块声明](.gitmodules)

```bash
git submodule add https://github.com/muouren17/evaluation-apis.git third_party/evaluation-apis
```

在 `go.mod` 中加入本地 `replace`。新增对其他服务的调用时，通过共享模块路径导入 Go 绑定，例如商家接口使用 `github.com/muouren17/evaluation-apis/api/business/v1`。[模块配置](go.mod) · [共享接口说明](third_party/evaluation-apis/README.md)

```text
replace github.com/muouren17/evaluation-apis => ./third_party/evaluation-apis
```

本服务的 HTTP、gRPC 和 handler 使用 `review-service/api/review/v1`。修改评价接口时，编辑本地 `api/review/v1/*.proto`，在项目根目录执行 `make api` 生成本服务的绑定和 OpenAPI。[HTTP 接入](internal/server/http.go) · [gRPC 接入](internal/server/grpc.go) · [本地生成配置](buf.gen.yaml)

本阶段把子模块更新到 `c694260`。共享仓库同步了评价审核字段，并发布商家服务的 `ReplyReview`、`AppealReview` 以及运营服务的 `AuditAppeal`，各自带有生成的 Go 绑定。[共享评价 Proto](third_party/evaluation-apis/api/review/v1/review.proto) · [共享商家 Proto](third_party/evaluation-apis/api/business/v1/business.proto) · [共享运营 Proto](third_party/evaluation-apis/api/operation/v1/operation.proto)

## 19. 修正申诉表名和审核请求

在 `cmd/gen/generate.go` 中将申诉表名改为 `review_appeal_info`，去掉原有尾部空格。按第 6 节运行生成器，GORM Gen 会生成文件名同样去掉尾部空格的申诉模型和查询。移除旧的带空格文件，保留新生成的 `review_appeal_info.gen.go`。[生成器源码](cmd/gen/generate.go) · [生成模型](internal/data/model/review_appeal_info.gen.go) · [生成查询](internal/data/query/review_appeal_info.gen.go)

在本地 `review.proto` 手写审核字段。`AuditReviewRequest` 增加长度至少为 `2` 的 `opReason`（字段 `4`）和可选 `opRemarks`（字段 `5`）。`AuditAppealRequest` 增加待审核的 `reviewID` 和 `opReason`，字段编号和校验规则如下。[审核请求](api/review/v1/review.proto)

```proto
message AuditAppealRequest {
    int64 appealID = 1 [(buf.validate.field).int64 = {gt: 0}];
    int64 reviewID = 2 [(buf.validate.field).int64 = {gt: 0}];
    int32 status = 3 [(buf.validate.field).int32 = {gt: 0}];
    string opUser = 4 [(buf.validate.field).string = {min_len: 2}];
    string opReason = 5 [(buf.validate.field).string = {min_len: 2}];
    optional string opRemarks = 6;
}
```

运行 `make api` 更新本服务的 Go 绑定和 `openapi.yaml`。这次改动重新分配了申诉审核请求的字段编号，使用旧版绑定的 gRPC 调用方需要同步 Proto 并重新生成客户端。[生成的 Go 消息](api/review/v1/review.pb.go) · [生成的 OpenAPI](openapi.yaml)

## 20. 保存商家申诉并返回申诉 ID

把 `ReviewRepo.AppealReview` 和 `ReviewUsecase.AppealReview` 的返回类型改为 `(*model.ReviewAppealInfo, error)`。`AppealReview` handler 仍将请求转换为 `biz.AppealParam`，成功时将查回的 `AppealID` 放进 `AppealReviewReply`。[用例签名](internal/biz/review.go) · [申诉响应](internal/service/review.go)

在 `internal/data/review.go` 中用 Snowflake 创建候选申诉 ID，初始状态设为 `10`（待审核）。仓储在同一事务中执行以下步骤。[申诉事务](internal/data/review.go)

1. 用 `OnConflict{DoNothing: true}` 尝试插入申诉。
2. 按 `review_id`、`store_id` 和待审核状态更新申诉原因、内容、图片及视频。
3. 按评价和店铺查回记录。仍待审核时返回这条记录，已审核时返回错误并回滚。重复提交待审核申诉时返回原有 `AppealID`。

复现重复提交时，数据库需要在 `review_appeal_info` 上约束 `(review_id, store_id)` 唯一，第二次插入才会触发冲突处理。此约束来自实际表结构，仓库目前缺少建表 SQL。[申诉模型](internal/data/model/review_appeal_info.gen.go)

## 21. 审核申诉并隐藏原评价

在 `internal/biz/param.go` 为 `AuditAppealParam` 增加 `AppealID`、`ReviewID`、`Status`、`OpUser` 和 `OpReason`。handler 从请求构造该参数，调用用例和仓储，返回审核后的申诉 ID 与状态。[业务参数](internal/biz/param.go) · [审核 handler](internal/service/review.go)

在 `AuditAppeal` 的事务中先按 `AppealID` 查询申诉。记录不存在或状态大于 `10` 时返回错误。随后按申诉 ID、评价 ID 和待审核状态做条件更新，写入 `status` 和 `op_user`。更新行数为 `0` 时返回“申诉状态已变化或评价 ID 不匹配”。[审核事务](internal/data/review.go)

当申诉状态更新为 `20`（申诉通过）时，在同一事务中将原评价的状态改为 `40`（隐藏）。如果更新行数为 `0`，再查询原评价以确认它已经隐藏。查不到评价或状态仍未隐藏时回滚事务。[原评价的状态处理](internal/data/review.go)

当前 `opReason` 已传给业务参数，`opRemarks` 已定义为请求的可选字段，审核原因和备注的持久化仍待接入。[请求转换](internal/service/review.go) · [审核写入](internal/data/review.go)

```bash
go test ./...
```

## 22. 补全评价列表接口与用户分页

手写修改本地 `review.proto`。给 `CreateReviewRequest` 增加大于 `0` 的 `storeID`（字段 `10`），并在 `CreateReview` 中把 `req.StoreID` 写进 `model.ReviewInfo.StoreID`，随评价一同入库。创建评价的 HTTP 和 gRPC 调用现在都需要传入该字段。[接口定义](api/review/v1/review.proto) · [创建评价字段映射](internal/service/review.go)

| RPC | 入口 | 请求字段 | 响应字段 |
| --- | --- | --- | --- |
| `ListReviewByUserID` | HTTP `GET /v1/{userID}/reviews` 和 gRPC | `userID`、`page`、`size` | `data` |
| `ListReviewByStoreID` | gRPC | `storeID`、`page`、`size` | `list` |

两种列表的 ID、`page` 和 `size` 均由 Protovalidate 校验为正数。HTTP 用户列表通过查询参数读取分页，例如 `GET /v1/5/reviews?page=1&size=10`。修改 Proto 后运行 `make api`，生成消息类型、gRPC 绑定、HTTP 绑定和 OpenAPI。[生成的 Go 消息](api/review/v1/review.pb.go) · [生成的 gRPC 绑定](api/review/v1/review_grpc.pb.go) · [生成的 HTTP 绑定](api/review/v1/review_http.pb.go) · [生成的 API 描述](openapi.yaml)

在 `ReviewUsecase` 中将 `page`、`size` 换算成 `offset = (page - 1) * size` 和 `limit = size`。用例收到非正页码时用第 `1` 页，收到非正或大于 `20` 的页大小时用 `10` 条。通过 HTTP 或 gRPC 访问时，非正分页参数会先被中间件拒绝。[分页用例](internal/biz/review.go)

补全 `ListReviewByUserID` 的手写仓储方法。用 GORM Gen 按 `user_id` 过滤，排除状态为 `40` 的隐藏评价和 `delete_at` 有值的记录，再按 `review_id`、主键 `id` 依次降序分页。handler 将结果逐条填入 Proto 的 `ReviewInfo`，放到 `ListReviewByUserIDReply.Data`。[用户列表查询](internal/data/review.go) · [响应映射](internal/service/review.go)

```go
q := r.data.Query.ReviewInfo
return q.WithContext(ctx).
    Where(q.UserID.Eq(userID), q.Status.Neq(40), q.DeleteAt.IsNull()).
    Order(q.ReviewID.Desc(), q.ID.Desc()).
    Offset(offset).Limit(limit).Find()
```

## 23. 接入 Elasticsearch 客户端

在项目根目录添加 Elasticsearch Go 客户端。[依赖版本](go.mod)

```bash
go get github.com/elastic/go-elasticsearch/v9@v9.5.3
```

在 `internal/conf/conf.proto` 的 `Bootstrap` 中增加 `Elasticsearch elasticsearch = 4;`，在 `Data` 中增加 `string review_index = 3;`，再声明 `Elasticsearch` 消息，将地址列表定义为 `repeated string addresses = 1;`。[手写配置定义](internal/conf/conf.proto)

在本地 `configs/config.yaml` 的 `data` 下加入 `review_index`，并在顶层配置 Elasticsearch 地址。`elasticsearch.addresses` 为空时应用初始化会返回错误。`review_index` 为空时使用 `reviews-v1`。下面用本机地址举例，`data` 中已有的 `database` 配置照第 5 节填写。[配置处理](internal/data/data.go)

```yaml
data:
  review_index: reviews-v1
elasticsearch:
  addresses:
    - http://127.0.0.1:9200
```

在 `internal/data/data.go` 手写 `NewESClient`，用 `elasticsearch.NewTyped` 构造共享客户端，清理函数用带 `3` 秒超时的上下文关闭客户端。把构造函数加入 `data.ProviderSet`，让 `NewData` 接收客户端并保存索引名。在 `wire.go` 给 `wireApp` 增加 `*conf.Elasticsearch`，然后在 `main.go` 中传入 `bc.Elasticsearch`。[数据层构造](internal/data/data.go) · [Wire 入口](cmd/review-service/wire.go) · [启动入口](cmd/review-service/main.go)

先运行 `make config` 生成 `conf.pb.go`，再运行 `make generate` 生成 `wire_gen.go` 并整理 Go 依赖。生成的 Wire 代码将 Elasticsearch 客户端传给 `NewData`，并收集各构造函数返回的清理函数。[生成的配置绑定](internal/conf/conf.pb.go) · [生成的注入代码](cmd/review-service/wire_gen.go)

```bash
make config
make generate
```

## 24. 查询店铺评价索引并验证分页

为 `ReviewRepo` 和 `ReviewUsecase` 增加 `ListReviewByStoreID`。仓储用配置好的索引执行 Elasticsearch 搜索，以 `store_id` 作精确匹配，用 `From(offset)` 和 `Size(limit)` 分页，并按 `review_id`、`id` 依次降序排序。当前索引查询的筛选条件是 `store_id`。验证时准备已有的评价文档，以及支持这些匹配和排序的索引字段。[仓储接口和用例](internal/biz/review.go) · [Elasticsearch 查询](internal/data/review.go)

遍历搜索命中的 `_source`，解码到 `model.ReviewInfo`。其中主键 `id` 先用 `json.Number` 接收，再转换为 `int64`，兼容数字和数字字符串。单条文档或主键解码失败时记录错误并跳过该条。`ListReviewByStoreID` 的 handler 将结果转成 Proto 的 `ReviewInfo` 并放进 `ListReviewByStoreIDReply.List`。[文档解码](internal/data/review.go) · [店铺列表响应](internal/service/review.go)

这一阶段手写 `internal/data/review_list_test.go`，用内存 SQLite 验证用户过滤、排序和分页，用模拟 Elasticsearch HTTP 服务验证索引路径、字符串主键解码和大整数 `review_id` 的精度。第 27 节记录后续增加的测试场景。[列表测试](internal/data/review_list_test.go)

```bash
go test ./internal/data -run 'TestListReviewBy(User|Store)ID' -count=1
go test ./...
```

## 25. 接入店铺评价的可选 Redis 客户端

在项目根目录添加 Redis 客户端和 `singleflight` 所在的 Go 模块。[依赖版本](go.mod)

```bash
go get github.com/go-redis/redis@v6.15.9+incompatible golang.org/x/sync@v0.21.0
```

在 `internal/conf/conf.proto` 的 `Data` 中手写 `Redis` 消息，定义 `network`、`addr`、`read_timeout` 和 `write_timeout`，其中读写超时使用 `google.protobuf.Duration`。在 `Data` 中加入 `Redis redis = 4;`。把 Redis 配置与已有的 `database`、`review_index` 放在同一个 `data` 下。[配置定义](internal/conf/conf.proto)

```yaml
data:
  redis:
    network: tcp
    addr: 127.0.0.1:6379
    read_timeout: 1s
    write_timeout: 1s
```

在 `internal/data/data.go` 手写 `NewRedis`，读取配置后创建客户端并执行 `PING`。地址为空时直接使用无缓存模式。`PING` 失败时关闭客户端、记录警告，应用继续启动。把 `NewRedis` 加入 `data.ProviderSet`，让 `NewData` 接收 `*redis.Client` 并保存在共享的 `Data` 中。应用退出时由 `NewData` 的清理函数关闭 Redis 客户端。[Redis 构造与清理](internal/data/data.go)

运行 `make config` 生成 `internal/conf/conf.pb.go`，再运行 `make generate` 更新 `cmd/review-service/wire_gen.go` 和 Go 依赖。生成的 Wire 代码调用 `NewRedis(confData)`，再把返回的客户端传给 `NewData`。[生成的配置绑定](internal/conf/conf.pb.go) · [生成的 Wire 注入](cmd/review-service/wire_gen.go)

```bash
make config
make generate
```

## 26. 缓存店铺评价的搜索结果并合并并发查询

在 `ListReviewByStoreID` 中用索引名、店铺 ID、`offset` 和 `limit` 生成缓存键。`getDataFromES` 从键解析参数，验证键的格式、索引前缀、正数店铺 ID、非负偏移量和正数条数，再执行第 24 节的 Elasticsearch 查询。缓存值是 `resp.Hits` 序列化后的 JSON。[缓存键和索引查询](internal/data/review.go)

```text
review-service:v2:<index>:store:<storeID>:offset:<offset>:limit:<limit>
```

在 `getDataBySingleflight` 中调用 `singleflight.Group.Do(key, ...)`。同一进程内，同一个键正在读取时，并发请求共享这次 Redis 或 Elasticsearch 的查询结果。[并发请求合并](internal/data/review.go)

1. Redis 命中时直接读取缓存的 `Hits`。
2. Redis 返回 `redis.Nil` 时查询 Elasticsearch，并以 `10` 秒有效期回填 Redis。
3. Redis 未启用或读取出错时直接查询 Elasticsearch。读取和回填出错会记录警告，Elasticsearch 查询错误则返回给调用方。

## 27. 用 MySQL 核验店铺评价的可见性

解码缓存或 Elasticsearch 返回的 `Hits` 后，从命中文档中提取评价 ID。在手写的 `filterVisibleStoreReviews` 中，用 GORM Gen 批量查询 MySQL，筛出评价 ID 命中、`store_id` 匹配、`status` 不等于 `40` 且 `delete_at` 为空的记录。按搜索结果原有顺序保留这些 ID 对应的文档。即使缓存还包含已隐藏的评价，这一步也会按 MySQL 的最新状态将它过滤掉。[可见性核验](internal/data/review.go)

核验发生在 Elasticsearch 分页之后，所以返回条数可能少于 `limit`。验证店铺列表时，让索引中的 `review_id` 与 MySQL 中同店铺的可见评价对应。MySQL 查询失败时将错误返回给调用方。[店铺列表仓储](internal/data/review.go)

更新手写的 `review_list_test.go`。店铺列表测试使用内存 SQLite 和模拟 Elasticsearch，覆盖分页参数、缓存关闭、Redis 读取失败，以及隐藏、删除、缺失和店铺不符的评价被过滤。直接调用 `getDataFromES` 的测试覆盖非法缓存键。[仓储测试](internal/data/review_list_test.go)

```bash
go test ./internal/data -run 'TestListReviewBy(User|Store)ID|TestGetDataFromESRejectsInvalidReviewCacheKey' -count=1
go test ./...
```
