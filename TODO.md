# SnapTranslate 待办清单 (TODO)

## 待完成：纯 Go ONNX Runtime + PP-OCRv6 离线引擎真机验证与全内置打包

> 纯 Go C-API 驱动（`internal/ocr/ort_windows.go`）、PP-OCRv6 DBNet+CTC 引擎（`internal/ocr/ppocrv6_windows.go`）、Umi-OCR `tbpu` 段落合并（`internal/ocr/tbpu.go`）、设置页 UI 及单文件安装器内嵌解压管线（`scripts/build-setup.mjs`、`cmd/setup/setup_windows.go`）均已开发完毕并通过单元测试。

### 1. 准备本地模型与运行库文件
将以下文件放入 `vendor-cache/ppocrv6/`（该目录已被 `.gitignore` 忽略，不会污染 Git 仓库）：

- [x] `rec_inference.yml`（百度官方 PP-OCRv6 18,708 字符字典，已就绪）
- [ ] `det.onnx`（9.42 MB）：下载 [PP-OCRv6_small_det_onnx/inference.onnx](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_det_onnx/resolve/main/inference.onnx) 并重命名为 `det.onnx`
- [ ] `rec.onnx`（20.18 MB）：下载 [PP-OCRv6_small_rec_onnx/inference.onnx](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx/resolve/main/inference.onnx) 并重命名为 `rec.onnx`
- [ ] `onnxruntime.dll`：下载 [onnxruntime-win-x64-1.20.1.zip](https://github.com/microsoft/onnxruntime/releases/download/v1.20.1/onnxruntime-win-x64-1.20.1.zip) 并解压取出 `lib/onnxruntime.dll`

*(可选超轻量档位：`det.onnx` 与 `rec.onnx` 也可替换为 `PP-OCRv6_tiny_det_onnx` 1.70 MB + `PP-OCRv6_tiny_rec_onnx` 4.26 MB，代码自动兼容。)*

### 2. 真机实测 PP-OCRv6 识别精确度与耗时
```powershell
cd d:\Project\learning\snap-translate
$env:GOFLAGS="-buildvcs=false"
go test -v ./internal/ocr -run TestPPOCRv6LiveInference
```
- [ ] 核对中英文混排、代码片段、小字与多行自然段识别精确度及单次耗时
- [ ] 如有需要，微调 `ppocrDetThresh` / `ppocrDetUnclipRatio` / `ctcGreedyDecode`

### 3. 全内置单文件安装包构建与新版本发布
- [ ] 更新版本号（如 `1.2.0`）与 `README.md`
- [ ] 运行 `pnpm run build:setup` 生成内嵌 PP-OCRv6 的单文件安装程序
- [ ] 推送新 Tag 并发布 GitHub Release（仅上传单文件安装包）
