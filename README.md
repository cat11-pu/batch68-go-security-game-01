# batch68-go-safety-net-14

- 模块路径：`gsb/batch68-go-safety-net-14`
- 包名：`task`
- 实现文件：`tsig_mac_window.go`
- 用例目录：`tests/`

## 题面

超窗请求的执行次数与摘要链断链拒绝率必须在同一实现里同时达标：验收面一 超出宽容窗的请求执行次数为 0，带服务器时刻的已签名时间错误返回率 100%；验收面二 前置摘要链断裂的请求拒绝率 100%，两段以上消息流的每段摘要都带入下一段。允许的权衡是在 MaxSkewSeconds 上限内调整宽容秒数以降低误拒，但不得以牺牲任一验收面为代价；验收必须同时满足两个阈值，并保证错误答复签名、截断策略与快照恢复功能正确。必须通过真实请求运行、时刻偏移采样与链式消息压测复现和定位，只读源码无法判断。 在线稳定性（并发下无崩溃、死锁、泄漏）与刁钻边界（空值、重复、越界、时序交错）也必须同时守住；必须依赖终端工具链反复运行、采样、压测与追踪，静态读源码不足以下结论。

签名时刻已经超出宽容窗的请求照样被执行并改动了记录，返回的错误答复既没有签名也没有服务器时刻；多消息流的第二段没有带上第一段摘要，链校验形同虚设，而截断过短的摘要因为前缀相同被当成通过。

## 运行方式

```bash
go test ./...
```

当前沙箱内默认 `GOCACHE` 所在目录只读，裸跑会在初始化 build cache 时失败；在本工作区请使用：

```bash
export GOCACHE=$PWD/.build-cache GOPATH=$PWD/.build-gopath GOTMPDIR=$PWD/.build-tmp
go test ./...
```

`artifacts/validation/run_validation.sh` 已自动设置上述变量并执行完整验收。

## 本地验收与证据

题面两个验收面（超窗零执行 + 已签名带服务器时刻的 `TIMEERR` 100%；断链 100% 拒绝且每段摘要链入下一段）由 `tests/zz_acceptance_tsig_74400_test.go` 与真实 loopback HTTP 驱动 `artifacts/validation/cmd/tsig_acceptance` 覆盖。一键复跑格式、vet、全量测试、`-count=20`、race、profile/trace、HTTP 压测与变异检查：

```bash
./artifacts/validation/run_validation.sh
```

阈值与实测数字、报告路径、变异定位和环境 workaround 见 `artifacts/validation/VALIDATION.md`。沙箱内默认 Go cache 只读时，脚本会把 `GOCACHE/GOPATH/GOTMPDIR` 指向工作区 `.build-cache/`、`.build-gopath/`、`.build-tmp/`。
