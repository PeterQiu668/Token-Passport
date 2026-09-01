# Stage 8 Compliance Gate

阶段 8 将“材料准备”与“真实法律/生产验收”分开：

- `PASS`：工具、字段检查、流程清单或离线 dry-run 本身完整。
- `FAIL`：输入无效、字段结构错误或检查器发现确定性缺陷。
- `BLOCKED`：需要法务签字、真实 Provider 授权、测试租户或生产环境。

执行：

```powershell
node .\scripts\compliance\stage8-gate.mjs
node --test .\tests\compliance\stage8.test.mjs
```

报告写入 `output/go-live/stage-8/`。检查器不会联网复核免费额度，也不会把 registry 数字转换成平台承诺。
