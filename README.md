# batch69-go-game-frame-reorder-buffer

本包处理视频回放中按显示帧装配解码片带：解码器输出的片带可能乱序到达，装配器在片带齐备后封口，并按显示帧号把完整帧交给呈现端。

- 模块路径：`gsb/batch69-go-game-frame-reorder-buffer`
- 包名：`task`
- 实现文件：`frame_reorder_buffer.go`
- 核心类型：`SliceFrameAssembler`
- 用例目录：`tests/`

## 业务边界

- 每个显示帧的片带计划在开帧时确定，片带号必须落在计划内且每号只能贴一次。
- 片带必须携带当前解码代际，旧代际片带一律拒绝。
- 只有片带齐备的显示帧才能封口，封口后不再接受任何补片。
- 显示水位只向前推进，水位以下的帧号不得重新开帧。
- 显示帧数、每帧片带计划与等待队列都受配置上限约束。
- 账本以不透明载荷整份冻结与载入；被拒绝的载入不得改动现有账。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch69-go-game-frame-reorder-buffer"`。
