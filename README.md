# batch69-go-game-exposure-histogram-adapt

本包处理游戏渲染中按镜头计量的曝光坡道：游戏场景的每个镜头开启后按稀疏亮度波段记账，坡道把当前曝光偏移推向已设定的目标，并在保持窗口内提交或放弃。

- 模块路径：`gsb/batch69-go-game-exposure-histogram-adapt`
- 包名：`task`
- 实现文件：`exposure_histogram_adapt.go`
- 核心类型：`ExposureRampLedger`
- 用例目录：`tests/`

## 业务边界

- 每个镜头只允许一个在用标识；空标识、越界分位与重复开镜都会被拒绝。
- 一帧内同一亮度波段只能记一次，帧号不得回退；坡道阶段之外不接受计量。
- 目标曝光偏移必须落在配置区间内；保持窗口耗尽后仍未提交的坡道会被清扫。
- 活动镜头数、每镜头波段数与单次坡道推进的比较条数都受配置上限约束。
- 账本以不透明载荷整份冻结与载入；被拒绝的载入不得改动现有账。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch69-go-game-exposure-histogram-adapt"`。
