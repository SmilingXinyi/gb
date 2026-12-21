package tencent // pragma: allowlist secret

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tencentyun/cos-go-sdk-v5" // pragma: allowlist secret

	"github.com/SmilingXinyi/gb/oss"
)

// InitiateMultipart starts a COS multipart upload and returns the upload ID.
func (receiver *adapter) InitiateMultipart(ctx context.Context, bucket, key string, options *oss.PutOptions) (string, error) {
	client, err := receiver.getClient(bucket)
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", &oss.ErrInvalidConfig{Field: "Key", Message: "required"}
	}

	result, _, err := client.Object.InitiateMultipartUpload(ctx, key, buildInitiateMultipartOptions(options))
	if err != nil {
		return "", fmt.Errorf("oss/tencent: initiate multipart %s: %w", key, err) // pragma: allowlist secret
	}
	if result == nil || result.UploadID == "" {
		return "", fmt.Errorf("oss/tencent: initiate multipart %s: empty upload id", key) // pragma: allowlist secret
	}
	return result.UploadID, nil
}

// UploadPart uploads one COS multipart part and returns the unquoted ETag.
// When size >= 0, ContentLength is set so non-seekable readers can upload.
func (receiver *adapter) UploadPart(ctx context.Context, bucket, key, uploadID string, partNumber int, reader io.Reader, size int64) (string, error) {
	client, err := receiver.getClient(bucket)
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", &oss.ErrInvalidConfig{Field: "Key", Message: "required"}
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return "", err
	}
	if err = oss.ValidatePartNumber(partNumber); err != nil {
		return "", err
	}

	partOptions := &cos.ObjectUploadPartOptions{}
	if size >= 0 {
		partOptions.ContentLength = size
	}

	response, err := client.Object.UploadPart(ctx, key, uploadID, partNumber, reader, partOptions)
	if err != nil {
		return "", fmt.Errorf("oss/tencent: upload part %s #%d: %w", key, partNumber, err) // pragma: allowlist secret
	}
	if response == nil {
		return "", fmt.Errorf("oss/tencent: upload part %s #%d: empty response", key, partNumber) // pragma: allowlist secret
	}
	return oss.NormalizeETag(response.Header.Get("ETag")), nil
}

// CompleteMultipart finishes a COS multipart upload after sorting parts by PartNumber.
func (receiver *adapter) CompleteMultipart(ctx context.Context, bucket, key, uploadID string, parts []oss.CompletedPart) error {
	client, err := receiver.getClient(bucket)
	if err != nil {
		return err
	}
	if key == "" {
		return &oss.ErrInvalidConfig{Field: "Key", Message: "required"}
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return err
	}
	if err = oss.ValidateCompletedParts(parts); err != nil {
		return err
	}

	completeOptions := &cos.CompleteMultipartUploadOptions{
		Parts: sortedCOSParts(parts),
	}
	_, _, err = client.Object.CompleteMultipartUpload(ctx, key, uploadID, completeOptions)
	if err != nil {
		return fmt.Errorf("oss/tencent: complete multipart %s: %w", key, err) // pragma: allowlist secret
	}
	return nil
}

// AbortMultipart cancels a COS multipart upload and discards uploaded parts.
func (receiver *adapter) AbortMultipart(ctx context.Context, bucket, key, uploadID string) error {
	client, err := receiver.getClient(bucket)
	if err != nil {
		return err
	}
	if key == "" {
		return &oss.ErrInvalidConfig{Field: "Key", Message: "required"}
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return err
	}

	_, err = client.Object.AbortMultipartUpload(ctx, key, uploadID)
	if err != nil {
		return fmt.Errorf("oss/tencent: abort multipart %s: %w", key, err) // pragma: allowlist secret
	}
	return nil
}

// MultipartPut uploads reader by splitting it into parts automatically.
func (receiver *adapter) MultipartPut(ctx context.Context, bucket, key string, reader io.Reader, size int64, options *oss.MultipartPutOptions) error {
	return oss.UploadMultipart(ctx, receiver, bucket, key, reader, size, options)
}

// SignUploadPartURL builds a presigned PUT URL for one COS multipart part.
func (receiver *adapter) SignUploadPartURL(ctx context.Context, bucket, key, uploadID string, partNumber int, expireSeconds int64) (string, error) {
	client, err := receiver.getClient(bucket)
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", &oss.ErrInvalidConfig{Field: "Key", Message: "required"}
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return "", err
	}
	if err = oss.ValidatePartNumber(partNumber); err != nil {
		return "", err
	}
	if expireSeconds <= 0 {
		return "", &oss.ErrInvalidConfig{Field: "Expire", Message: "must be greater than 0"}
	}

	query := url.Values{}
	query.Set("partNumber", strconv.Itoa(partNumber))
	query.Set("uploadId", uploadID)
	presignedURL, err := client.Object.GetPresignedURL(
		ctx,
		http.MethodPut,
		key,
		receiver.config.AccessKey,
		receiver.config.SecretKey,
		time.Duration(expireSeconds)*time.Second,
		&cos.PresignedURLOptions{Query: &query},
	)
	if err != nil {
		return "", fmt.Errorf("oss/tencent: sign upload part %s #%d: %w", key, partNumber, err) // pragma: allowlist secret
	}
	return presignedURL.String(), nil
}

// buildInitiateMultipartOptions maps PutOptions onto COS initiate headers.
func buildInitiateMultipartOptions(options *oss.PutOptions) *cos.InitiateMultipartUploadOptions {
	initiateOptions := &cos.InitiateMultipartUploadOptions{
		ObjectPutHeaderOptions: &cos.ObjectPutHeaderOptions{},
	}
	if options == nil {
		return initiateOptions
	}

	initiateOptions.ContentType = options.ContentType
	initiateOptions.XCosStorageClass = options.StorageClass
	if len(options.Metadata) > 0 {
		initiateOptions.XCosMetaXXX = &http.Header{}
		for metaKey, metaValue := range options.Metadata {
			fullKey := metaKey
			if !strings.HasPrefix(strings.ToLower(metaKey), "x-cos-meta-") {
				fullKey = "x-cos-meta-" + metaKey
			}
			initiateOptions.XCosMetaXXX.Add(fullKey, metaValue)
		}
	}
	if options.ACL != "" {
		initiateOptions.ACLHeaderOptions = &cos.ACLHeaderOptions{
			XCosACL: options.ACL,
		}
	}
	return initiateOptions
}

// sortedCOSParts copies parts, sorts them by PartNumber, and quotes ETags for COS.
func sortedCOSParts(parts []oss.CompletedPart) []cos.Object {
	sortedParts := append([]oss.CompletedPart(nil), parts...)
	sort.Slice(sortedParts, func(left, right int) bool {
		return sortedParts[left].PartNumber < sortedParts[right].PartNumber
	})

	cosParts := make([]cos.Object, 0, len(sortedParts))
	for _, part := range sortedParts {
		cosParts = append(cosParts, cos.Object{
			PartNumber: part.PartNumber,
			ETag:       quoteETag(part.ETag),
		})
	}
	return cosParts
}

// quoteETag wraps an ETag in quotes when the caller stored the unquoted form.
func quoteETag(etag string) string {
	normalized := oss.NormalizeETag(etag)
	if normalized == "" {
		return ""
	}
	return `"` + normalized + `"`
}
