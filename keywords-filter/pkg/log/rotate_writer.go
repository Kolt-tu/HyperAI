package log

import (
	"gopkg.in/natefinch/lumberjack.v2"
	"io"
	"sync"
)

type fileRotateWriter struct {
	data map[string]io.Writer
	sync.RWMutex
}

func (frw *fileRotateWriter) getWriter(logPath string) io.Writer {
	frw.RLock()
	defer frw.RUnlock()
	return frw.data[logPath]
}

func (frw *fileRotateWriter) setWriter(logPath string, w io.Writer) io.Writer {
	frw.Lock()
	defer frw.Unlock()
	frw.data[logPath] = w
	return w
}

var _fileRotateWriter = &fileRotateWriter{data: map[string]io.Writer{}}

func GetRotateWriter(logPath string) io.Writer {
	if logPath == "" {
		panic("日志文件路径不能为空")
	}
	if writer := _fileRotateWriter.getWriter(logPath); writer != nil {
		return writer
	}
	writer := &lumberjack.Logger{
		Filename:   logPath,
		MaxSize:    1,  // 单文件 1MB 自动切分
		MaxBackups: 15, // 最多保留 15 个备份
		MaxAge:     7,  // 最多保留 7 天
		LocalTime:  true,
	}
	return _fileRotateWriter.setWriter(logPath, writer)
}