//go:build windows

package ocr

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// 本文件实现纯 Go（零 CGO）动态调用微软官方 onnxruntime.dll 的 C-API 封装。
// 通过 OrtGetApiBase()->GetApi(17) 获取标准 OrtApi 虚函数表，兼容 ONNX Runtime v1.17 ~ v1.32+。
// 所有原生内存拷贝均通过 kernel32.RtlMoveMemory 完成，满足 go vet 安全检查且无 GC 悬挂指针风险。

const (
	ortAPIVersion = 17

	ortLoggingLevelError     = 3
	ortGraphOptEnableAll     = 99
	ortTensorElemTypeFloat32 = 1
	ortArenaAllocator        = 1
	ortMemTypeDefault        = 0

	// 以下索引严格对应 onnxruntime_c_api.h 中 struct OrtApi 的函数指针顺序（v1.17+ 永久向后兼容）
	ortIdxGetErrorMessage                = 2
	ortIdxCreateEnv                      = 3
	ortIdxCreateSession                  = 7
	ortIdxRun                            = 9
	ortIdxCreateSessionOptions           = 10
	ortIdxSetSessionGraphOptLevel        = 23
	ortIdxSetIntraOpNumThreads           = 24
	ortIdxSetInterOpNumThreads           = 25
	ortIdxSessionGetInputName            = 36
	ortIdxSessionGetOutputName           = 37
	ortIdxCreateTensorWithDataAsOrtValue = 49
	ortIdxGetTensorMutableData           = 51
	ortIdxGetDimensionsCount             = 61
	ortIdxGetDimensions                  = 62
	ortIdxGetTensorTypeAndShape          = 65
	ortIdxCreateCpuMemoryInfo            = 69
	ortIdxAllocatorFree                  = 76
	ortIdxGetAllocatorWithDefaultOptions = 78
	ortIdxReleaseEnv                     = 92
	ortIdxReleaseStatus                  = 93
	ortIdxReleaseMemoryInfo              = 94
	ortIdxReleaseSession                 = 95
	ortIdxReleaseValue                   = 96
	ortIdxReleaseTensorTypeAndShapeInfo  = 99
	ortIdxReleaseSessionOptions          = 100

	ortVtableCopyCount = 104
)

var (
	ortKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procRtlMoveMem   = ortKernel32.NewProc("RtlMoveMemory")
	procLstrlenA     = ortKernel32.NewProc("lstrlenA")
)

// ortRuntime 持有已加载的 onnxruntime.dll、OrtApi 虚表、全局 Env、CPU MemoryInfo 与默认分配器。
type ortRuntime struct {
	dll       *syscall.LazyDLL
	fn        [ortVtableCopyCount]uintptr
	env       uintptr
	memInfo   uintptr
	allocator uintptr
	version   string
}

// ortSession 封装单个已加载到内存中的 ONNX 模型推理会话（如 det.onnx 或 rec.onnx）。
type ortSession struct {
	rt         *ortRuntime
	handle     uintptr
	inputName  string
	outputName string
	inputCStr  []byte
	outputCStr []byte
}

// copyNativeBytes 使用 RtlMoveMemory 将原生指针指向的字节复制到 Go 切片中（通过 go vet 检查）。
func copyNativeBytes(dst []byte, srcPtr uintptr) {
	if len(dst) == 0 || srcPtr == 0 {
		return
	}
	_, _, _ = procRtlMoveMem.Call(
		uintptr(unsafe.Pointer(&dst[0])),
		srcPtr,
		uintptr(len(dst)),
	)
}

// readNativeCString 读取以 NUL 结尾的原生 UTF-8 C 字符串。
func readNativeCString(cstrPtr uintptr) string {
	if cstrPtr == 0 {
		return ""
	}
	n, _, _ := procLstrlenA.Call(cstrPtr)
	if n == 0 || n > 1<<20 {
		return ""
	}
	buf := make([]byte, n)
	copyNativeBytes(buf, cstrPtr)
	return string(buf)
}

func makeCString(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// loadOrtRuntime 加载指定路径的 onnxruntime.dll 并初始化 OrtApi 虚表与运行环境。
func loadOrtRuntime(dllPath string) (*ortRuntime, error) {
	dll := syscall.NewLazyDLL(dllPath)
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("加载 onnxruntime.dll 失败: %w", err)
	}

	procGetApiBase := dll.NewProc("OrtGetApiBase")
	if err := procGetApiBase.Find(); err != nil {
		return nil, fmt.Errorf("未找到 OrtGetApiBase 导出函数: %w", err)
	}

	basePtr, _, _ := procGetApiBase.Call()
	if basePtr == 0 {
		return nil, errors.New("OrtGetApiBase 返回空指针")
	}

	// OrtApiBase 结构体包含两个函数指针：[0] GetApi(uint32), [1] GetVersionString()
	var baseVtable [2]uintptr
	_, _, _ = procRtlMoveMem.Call(
		uintptr(unsafe.Pointer(&baseVtable[0])),
		basePtr,
		unsafe.Sizeof(baseVtable),
	)
	if baseVtable[0] == 0 {
		return nil, errors.New("OrtApiBase.GetApi 为空")
	}

	var verStr string
	if baseVtable[1] != 0 {
		vPtr, _, _ := syscall.SyscallN(baseVtable[1])
		verStr = readNativeCString(vPtr)
	}

	apiPtr, _, _ := syscall.SyscallN(baseVtable[0], uintptr(ortAPIVersion))
	if apiPtr == 0 {
		return nil, fmt.Errorf("当前 onnxruntime.dll (%s) 不支持 ORT API v%d，请使用 v1.17 及以上版本", verStr, ortAPIVersion)
	}

	rt := &ortRuntime{
		dll:     dll,
		version: verStr,
	}
	_, _, _ = procRtlMoveMem.Call(
		uintptr(unsafe.Pointer(&rt.fn[0])),
		apiPtr,
		unsafe.Sizeof(rt.fn),
	)

	// 创建全局 OrtEnv
	logID := makeCString("SnapTranslatePPOCRv6")
	status, _, _ := syscall.SyscallN(
		rt.fn[ortIdxCreateEnv],
		uintptr(ortLoggingLevelError),
		uintptr(unsafe.Pointer(&logID[0])),
		uintptr(unsafe.Pointer(&rt.env)),
	)
	if err := rt.checkStatus(status); err != nil {
		return nil, fmt.Errorf("CreateEnv 失败: %w", err)
	}

	// 创建 CPU 内存描述信息
	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxCreateCpuMemoryInfo],
		uintptr(ortArenaAllocator),
		uintptr(ortMemTypeDefault),
		uintptr(unsafe.Pointer(&rt.memInfo)),
	)
	if err := rt.checkStatus(status); err != nil {
		rt.Close()
		return nil, fmt.Errorf("CreateCpuMemoryInfo 失败: %w", err)
	}

	// 获取默认内存分配器（用于查询模型输入/输出张量名）
	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxGetAllocatorWithDefaultOptions],
		uintptr(unsafe.Pointer(&rt.allocator)),
	)
	if err := rt.checkStatus(status); err != nil {
		rt.Close()
		return nil, fmt.Errorf("GetAllocatorWithDefaultOptions 失败: %w", err)
	}

	return rt, nil
}

func (rt *ortRuntime) checkStatus(status uintptr) error {
	if status == 0 {
		return nil
	}
	defer syscall.SyscallN(rt.fn[ortIdxReleaseStatus], status)
	msgPtr, _, _ := syscall.SyscallN(rt.fn[ortIdxGetErrorMessage], status)
	msg := readNativeCString(msgPtr)
	if msg == "" {
		msg = "未知 ONNX Runtime 错误"
	}
	return errors.New(msg)
}

func (rt *ortRuntime) Close() {
	if rt == nil {
		return
	}
	if rt.memInfo != 0 {
		_, _, _ = syscall.SyscallN(rt.fn[ortIdxReleaseMemoryInfo], rt.memInfo)
		rt.memInfo = 0
	}
	if rt.env != 0 {
		_, _, _ = syscall.SyscallN(rt.fn[ortIdxReleaseEnv], rt.env)
		rt.env = 0
	}
}

// NewSession 从本地 .onnx 文件创建一个优化后的 CPU 推理会话，并自动读取输入/输出张量名。
func (rt *ortRuntime) NewSession(modelPath string, numThreads int) (*ortSession, error) {
	if numThreads <= 0 {
		numThreads = 4
	}
	var opts uintptr
	status, _, _ := syscall.SyscallN(rt.fn[ortIdxCreateSessionOptions], uintptr(unsafe.Pointer(&opts)))
	if err := rt.checkStatus(status); err != nil {
		return nil, err
	}
	defer syscall.SyscallN(rt.fn[ortIdxReleaseSessionOptions], opts)

	status, _, _ = syscall.SyscallN(rt.fn[ortIdxSetIntraOpNumThreads], opts, uintptr(numThreads))
	if err := rt.checkStatus(status); err != nil {
		return nil, err
	}
	status, _, _ = syscall.SyscallN(rt.fn[ortIdxSetInterOpNumThreads], opts, 1)
	if err := rt.checkStatus(status); err != nil {
		return nil, err
	}
	status, _, _ = syscall.SyscallN(rt.fn[ortIdxSetSessionGraphOptLevel], opts, uintptr(ortGraphOptEnableAll))
	if err := rt.checkStatus(status); err != nil {
		return nil, err
	}

	// Windows 平台下 OrtApi::CreateSession 接收 UTF-16 宽字符路径（wchar_t*）
	wPath, err := syscall.UTF16PtrFromString(modelPath)
	if err != nil {
		return nil, err
	}

	var sessHandle uintptr
	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxCreateSession],
		rt.env,
		uintptr(unsafe.Pointer(wPath)),
		opts,
		uintptr(unsafe.Pointer(&sessHandle)),
	)
	if err := rt.checkStatus(status); err != nil {
		return nil, fmt.Errorf("加载 ONNX 模型失败 (%s): %w", modelPath, err)
	}

	// 读取第 0 个输入名与第 0 个输出名
	var inNamePtr, outNamePtr uintptr
	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxSessionGetInputName],
		sessHandle,
		0,
		rt.allocator,
		uintptr(unsafe.Pointer(&inNamePtr)),
	)
	if err := rt.checkStatus(status); err != nil {
		_, _, _ = syscall.SyscallN(rt.fn[ortIdxReleaseSession], sessHandle)
		return nil, err
	}
	inName := readNativeCString(inNamePtr)
	_, _, _ = syscall.SyscallN(rt.fn[ortIdxAllocatorFree], rt.allocator, inNamePtr)

	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxSessionGetOutputName],
		sessHandle,
		0,
		rt.allocator,
		uintptr(unsafe.Pointer(&outNamePtr)),
	)
	if err := rt.checkStatus(status); err != nil {
		_, _, _ = syscall.SyscallN(rt.fn[ortIdxReleaseSession], sessHandle)
		return nil, err
	}
	outName := readNativeCString(outNamePtr)
	_, _, _ = syscall.SyscallN(rt.fn[ortIdxAllocatorFree], rt.allocator, outNamePtr)

	return &ortSession{
		rt:         rt,
		handle:     sessHandle,
		inputName:  inName,
		outputName: outName,
		inputCStr:  makeCString(inName),
		outputCStr: makeCString(outName),
	}, nil
}

func (s *ortSession) Close() {
	if s == nil || s.handle == 0 {
		return
	}
	_, _, _ = syscall.SyscallN(s.rt.fn[ortIdxReleaseSession], s.handle)
	s.handle = 0
}

// RunFloat32 执行单输入单输出的 float32 张量推理，返回输出 float32 数据及维度切片。
func (s *ortSession) RunFloat32(input []float32, shape []int64) ([]float32, []int64, error) {
	if len(input) == 0 || len(shape) == 0 {
		return nil, nil, errors.New("空输入张量")
	}
	rt := s.rt

	// 1. 将 Go []float32 包装为 OrtValue 张量（零拷贝传给 ONNX Runtime）
	var inputVal uintptr
	status, _, _ := syscall.SyscallN(
		rt.fn[ortIdxCreateTensorWithDataAsOrtValue],
		rt.memInfo,
		uintptr(unsafe.Pointer(&input[0])),
		uintptr(len(input)*4),
		uintptr(unsafe.Pointer(&shape[0])),
		uintptr(len(shape)),
		uintptr(ortTensorElemTypeFloat32),
		uintptr(unsafe.Pointer(&inputVal)),
	)
	if err := rt.checkStatus(status); err != nil {
		return nil, nil, fmt.Errorf("CreateTensor 失败: %w", err)
	}
	defer syscall.SyscallN(rt.fn[ortIdxReleaseValue], inputVal)

	// 2. 执行推理
	inNames := [1]uintptr{uintptr(unsafe.Pointer(&s.inputCStr[0]))}
	outNames := [1]uintptr{uintptr(unsafe.Pointer(&s.outputCStr[0]))}
	inVals := [1]uintptr{inputVal}
	var outVals [1]uintptr

	status, _, _ = syscall.SyscallN(
		rt.fn[ortIdxRun],
		s.handle,
		0, // run_options = NULL
		uintptr(unsafe.Pointer(&inNames[0])),
		uintptr(unsafe.Pointer(&inVals[0])),
		1,
		uintptr(unsafe.Pointer(&outNames[0])),
		1,
		uintptr(unsafe.Pointer(&outVals[0])),
	)
	if err := rt.checkStatus(status); err != nil {
		return nil, nil, fmt.Errorf("ONNX 推理执行失败: %w", err)
	}
	outVal := outVals[0]
	defer syscall.SyscallN(rt.fn[ortIdxReleaseValue], outVal)

	// 3. 读取输出张量的形状信息
	var shapeInfo uintptr
	status, _, _ = syscall.SyscallN(rt.fn[ortIdxGetTensorTypeAndShape], outVal, uintptr(unsafe.Pointer(&shapeInfo)))
	if err := rt.checkStatus(status); err != nil {
		return nil, nil, err
	}
	defer syscall.SyscallN(rt.fn[ortIdxReleaseTensorTypeAndShapeInfo], shapeInfo)

	var dimCount uintptr
	status, _, _ = syscall.SyscallN(rt.fn[ortIdxGetDimensionsCount], shapeInfo, uintptr(unsafe.Pointer(&dimCount)))
	if err := rt.checkStatus(status); err != nil {
		return nil, nil, err
	}
	outDims := make([]int64, dimCount)
	if dimCount > 0 {
		status, _, _ = syscall.SyscallN(
			rt.fn[ortIdxGetDimensions],
			shapeInfo,
			uintptr(unsafe.Pointer(&outDims[0])),
			dimCount,
		)
		if err := rt.checkStatus(status); err != nil {
			return nil, nil, err
		}
	}

	totalElems := int64(1)
	for _, d := range outDims {
		if d <= 0 {
			return nil, outDims, nil
		}
		totalElems *= d
	}

	// 4. 拷贝输出张量数据回 Go 内存，释放原生 OrtValue 后完全安全
	var dataPtr uintptr
	status, _, _ = syscall.SyscallN(rt.fn[ortIdxGetTensorMutableData], outVal, uintptr(unsafe.Pointer(&dataPtr)))
	if err := rt.checkStatus(status); err != nil {
		return nil, nil, err
	}

	outData := make([]float32, totalElems)
	if totalElems > 0 && dataPtr != 0 {
		_, _, _ = procRtlMoveMem.Call(
			uintptr(unsafe.Pointer(&outData[0])),
			dataPtr,
			uintptr(totalElems*4),
		)
	}
	return outData, outDims, nil
}
