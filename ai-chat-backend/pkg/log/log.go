package log

import (
	"errors"
	"fmt"
	"github.com/sirupsen/logrus"
	"io"
	"runtime"
)

type Logger struct {
	entry       *logrus.Entry
	level       string
	printCaller bool
	caller      func() (file string, line int, funcName string, err error)
}

func (l *Logger) getCallerInfo(level logrus.Level) map[string]interface{} {
	mp := make(map[string]interface{})
	if l.printCaller || level != logrus.InfoLevel {
		if file, line, funcName, err := l.caller(); err == nil {
			mp["file"] = fmt.Sprintf("%s:%d", file, line)
			mp["func"] = funcName
		}
	}
	return mp
}

func (l *Logger) log(level logrus.Level, args ...interface{}) {
	l.entry.WithFields(l.getCallerInfo(level)).Log(level, args...)
}
func (l *Logger) logf(level logrus.Level, format string, args ...interface{}) {
	l.entry.WithFields(l.getCallerInfo(level)).Logf(level, format, args...)
}

var logger *Logger

func init() {
	l := logrus.New()
	l.SetLevel(logrus.InfoLevel)
	l.AddHook(&errorHook{})
	logger = &Logger{
		entry:  logrus.NewEntry(l),
		caller: defaultCaller,
	}
}

func defaultCaller() (file string, line int, funcName string, err error) {
	pc, f, l, ok := runtime.Caller(4)
	if !ok {
		return "", 0, "", errors.New("caller failure")
	}
	return f, l, runtime.FuncForPC(pc).Name(), nil
}

func SetLevel(lvl string) {
	if level, err := logrus.ParseLevel(lvl); err == nil {
		logger.level = lvl
		logger.entry.Logger.Level = level
	}
}
func SetOutput(writer io.Writer) { logger.entry.Logger.SetOutput(writer) }
func SetPrintCaller(v bool)      { logger.printCaller = v }

func Info(args ...interface{})                 { logger.log(logrus.InfoLevel, args...) }
func InfoF(format string, args ...interface{}) { logger.logf(logrus.InfoLevel, format, args...) }
func Error(args ...interface{})                { logger.log(logrus.ErrorLevel, args...) }
func Fatal(args ...interface{})                { logger.log(logrus.FatalLevel, args...) }
