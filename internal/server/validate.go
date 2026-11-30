package server

import (
	"buf.build/go/protovalidate"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/validate"
	"google.golang.org/protobuf/proto"
)

func requestValidator() middleware.Middleware {
	return validate.Validator(func(value any) error {
		message, ok := value.(proto.Message)
		if !ok {
			return nil
		}
		return protovalidate.Validate(message)
	})
}
