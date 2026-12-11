# batch69-go-game-gbuffer-channel-pack

本包处理游戏渲染中 G-Buffer 的平面布局：每个渲染 pass 持有一份草稿布局和一份已提交的活动布局，平面按位宽在布局里依次排布，活动布局被读取期间可以加钉保护。

- 模块路径：`gsb/batch69-go-game-gbuffer-channel-pack`
- 包名：`task`
- 实现文件：`gbuffer_channel_pack.go`
- 核心类型：`LayoutPlaneLedger`
- 用例目录：`tests/`

## 业务边界

- 每个渲染 pass 在开启时声明平面上限，暂存平面不得超过该上限。
- 平面名在草稿内唯一，位宽必须落在配置范围内。
- 提交要求草稿非空且没有被钉住；带钉的 pass 不能被关闭。
- 钉计数只允许在活动布局存在时增加，去钉不得减到零以下。
- 渲染 pass 数、平面计划与钉计数都受配置上限约束。
- 布局账本以不透明载荷整份封存与载入；被拒绝的载入不得改动现有账。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch69-go-game-gbuffer-channel-pack"`。
