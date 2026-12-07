package link

import "fmt"

// 错误码是对外契约的一部分，业务前端据此区分展示。
const (
	CodeInvalidLink         = "invalid_link"
	CodeUnsupportedProtocol = "unsupported_protocol"
)

// ParseError 是脱敏后的解析错误，不包含原始链接、UUID 或密码。
type ParseError struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Protocol string `json:"protocol,omitempty"`
}

func (e *ParseError) Error() string {
	return e.Message
}

func errInvalid(format string, args ...any) *ParseError {
	return &ParseError{Code: CodeInvalidLink, Message: fmt.Sprintf(format, args...)}
}

func errUnsupported(format string, args ...any) *ParseError {
	return &ParseError{Code: CodeUnsupportedProtocol, Message: fmt.Sprintf(format, args...)}
}
