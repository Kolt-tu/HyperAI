package zerror

import (
	"errors"
	"fmt"
)

type ZError struct {
	ErrCode ZErrorCode `json:"err_code,omitempty"`
	ErrMsg  string     `json:"err_msg,omitempty"`
	errs    []error
}

func (e *ZError) Error() string {
	if e == nil {
		return ""
	}
	if e.ErrMsg != "" {
		return fmt.Sprintf("ErrCode:%s; ErrMsg:%s;", e.ErrCode, e.ErrMsg)
	}
	res := ""
	for i, err := range e.errs {
		if i == 0 {
			res = err.Error()
		} else {
			res += ";" + err.Error()
		}
	}
	return res
}

func NewByErr(err ...error) error {
	res := &ZError{errs: make([]error, 0)}
	for _, e := range err {
		if e == nil {
			continue
		}
		if ze, ok := e.(*ZError); ok {
			res.errs = append(res.errs, ze.errs...)
		} else {
			res.errs = append(res.errs, e)
		}
	}
	if len(res.errs) > 0 {
		return res
	}
	return nil
}

func NewByCode(errCode ZErrorCode, errMsg ...string) error {
	msg := ""
	if len(errMsg) > 0 {
		msg = errMsg[0]
	} else {
		msg = getErrMsg(errCode)
	}
	return &ZError{ErrCode: errCode, ErrMsg: msg}
}

func NewByMsg(msg string) error {
	return NewByErr(errors.New(msg))
}
