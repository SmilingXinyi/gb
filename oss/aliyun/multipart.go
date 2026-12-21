package aliyun

import (
	"context"
	"io"

	"github.com/SmilingXinyi/gb/oss"
)

// InitiateMultipart is not implemented by the Aliyun OSS adapter.
func (a *adapter) InitiateMultipart(_ context.Context, _, _ string, _ *oss.PutOptions) (string, error) {
	return "", notSupported("InitiateMultipart")
}

// UploadPart is not implemented by the Aliyun OSS adapter.
func (a *adapter) UploadPart(_ context.Context, _, _, _ string, _ int, _ io.Reader, _ int64) (string, error) {
	return "", notSupported("UploadPart")
}

// CompleteMultipart is not implemented by the Aliyun OSS adapter.
func (a *adapter) CompleteMultipart(_ context.Context, _, _, _ string, _ []oss.CompletedPart) error {
	return notSupported("CompleteMultipart")
}

// AbortMultipart is not implemented by the Aliyun OSS adapter.
func (a *adapter) AbortMultipart(_ context.Context, _, _, _ string) error {
	return notSupported("AbortMultipart")
}

// MultipartPut is not implemented by the Aliyun OSS adapter.
func (a *adapter) MultipartPut(_ context.Context, _, _ string, _ io.Reader, _ int64, _ *oss.MultipartPutOptions) error {
	return notSupported("MultipartPut")
}

// SignUploadPartURL is not implemented by the Aliyun OSS adapter.
func (a *adapter) SignUploadPartURL(_ context.Context, _, _, _ string, _ int, _ int64) (string, error) {
	return "", notSupported("SignUploadPartURL")
}

// notSupported builds an ErrNotSupported value for unimplemented multipart operations.
func notSupported(operation string) error {
	return &oss.ErrNotSupported{Provider: oss.ProviderAliyun, Operation: operation}
}
