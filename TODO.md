# SnapTranslate 待办清单 (TODO)

## 待完成：纯 Go ONNX Runtime + PP-OCRv6 离线引擎真机验证与全内置打包

> 纯 Go C-API 驱动（`internal/ocr/ort_windows.go`）、PP-OCRv6 DBNet+CTC 引擎（`internal/ocr/ppocrv6_windows.go`）、Umi-OCR `tbpu` 段落合并（`internal/ocr/tbpu.go`）、设置页 UI 及单文件安装器内嵌解压管线（`scripts/build-setup.mjs`、`cmd/setup/setup_windows.go`）均已开发完毕并通过单元测试。

### 1. 准备本地模型与运行库文件
将以下文件放入 `vendor-cache/ppocrv6/`（该目录已被 `.gitignore` 忽略，不会污染 Git 仓库）：

- [x] `rec_inference.yml`（百度官方 PP-OCRv6 18,708 字符字典，已就绪）
- [x] `det.onnx`（9.42 MB，PP-OCRv6_small_det_onnx）
- [x] `rec.onnx`（20.18 MB，PP-OCRv6_small_rec_onnx）
- [x] `onnxruntime.dll`（微软官方 ONNX Runtime v1.20.1 x64）

### 2. 真机实测 PP-OCRv6 识别精确度与耗时
```powershell
cd d:\Project\learning\snap-translate
$env:GOFLAGS="-buildvcs=false"
go test -v ./internal/ocr -run TestPPOCRv6LiveInference
```
- [x] 核对中英文混排、代码片段、小字与多行自然段识别精确度及单次耗时（热推理 ~270–295 ms）
- [x] 完成 `ppocrDetThresh=0.32` / `expandX=0.72` 桌面图标防粘连校准

### 3. 全内置单文件安装包构建与新版本发布
- [x] 运行 `pnpm run build:setup` 生成内嵌 PP-OCRv6 的单文件安装程序
- [x] 如确认升级发布：更新版本号（`1.2.0`）与 `README.md`，推送 Tag 并发布 GitHub Release
