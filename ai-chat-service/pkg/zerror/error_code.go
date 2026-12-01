package zerror

type ZErrorCode string

func getErrMsg(errCode ZErrorCode) string {
	if msg, ok := errorMsgs[errCode]; ok {
		return msg
	}
	return ""
}

var errorMsgs = map[ZErrorCode]string{}
