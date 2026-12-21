package cloudflare

import (
	"context"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/SmilingXinyi/gb/oss"
)

// InitiateMultipart starts an R2 multipart upload and returns the upload ID.
func (receiver *adapter) InitiateMultipart(ctx context.Context, bucket, key string, options *oss.PutOptions) (string, error) {
	resolvedBucket, err := receiver.resolveBucket(bucket)
	if err != nil {
		return "", err
	}
	if err = requireKey(key); err != nil {
		return "", err
	}
	if err = validatePutOptions(options); err != nil {
		return "", err
	}

	input := &s3.CreateMultipartUploadInput{
		Bucket: aws.String(resolvedBucket),
		Key:    aws.String(key),
	}
	if options != nil {
		if options.ContentType != "" {
			input.ContentType = aws.String(options.ContentType)
		}
		if options.StorageClass != "" {
			input.StorageClass = types.StorageClass(options.StorageClass)
		}
		if len(options.Metadata) > 0 {
			input.Metadata = userMetadata(options.Metadata)
		}
	}

	output, err := receiver.client.CreateMultipartUpload(ctx, input)
	if err != nil {
		return "", classifyError(err, "initiate multipart", resolvedBucket, key)
	}
	if output == nil || aws.ToString(output.UploadId) == "" {
		return "", fmt.Errorf("oss/cloudflare: initiate multipart %s/%s: empty upload id", resolvedBucket, key)
	}
	return aws.ToString(output.UploadId), nil
}

// UploadPart uploads one R2 multipart part and returns the unquoted ETag.
// When size >= 0, ContentLength is set so non-seekable readers can upload.
func (receiver *adapter) UploadPart(ctx context.Context, bucket, key, uploadID string, partNumber int, reader io.Reader, size int64) (string, error) {
	resolvedBucket, err := receiver.resolveBucket(bucket)
	if err != nil {
		return "", err
	}
	if err = requireKey(key); err != nil {
		return "", err
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return "", err
	}
	if err = oss.ValidatePartNumber(partNumber); err != nil {
		return "", err
	}

	input := &s3.UploadPartInput{
		Bucket:     aws.String(resolvedBucket),
		Key:        aws.String(key),
		UploadId:   aws.String(uploadID),
		PartNumber: aws.Int32(int32(partNumber)),
		Body:       reader,
	}
	if size >= 0 {
		input.ContentLength = aws.Int64(size)
	}

	output, err := receiver.client.UploadPart(ctx, input)
	if err != nil {
		return "", classifyError(err, "upload part", resolvedBucket, key)
	}
	if output == nil {
		return "", fmt.Errorf("oss/cloudflare: upload part %s/%s: empty response", resolvedBucket, key)
	}
	return oss.NormalizeETag(aws.ToString(output.ETag)), nil
}

// CompleteMultipart finishes an R2 multipart upload after sorting parts by PartNumber.
func (receiver *adapter) CompleteMultipart(ctx context.Context, bucket, key, uploadID string, parts []oss.CompletedPart) error {
	resolvedBucket, err := receiver.resolveBucket(bucket)
	if err != nil {
		return err
	}
	if err = requireKey(key); err != nil {
		return err
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return err
	}
	if err = oss.ValidateCompletedParts(parts); err != nil {
		return err
	}

	_, err = receiver.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(resolvedBucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{
			Parts: sortedS3Parts(parts),
		},
	})
	return classifyError(err, "complete multipart", resolvedBucket, key)
}

// AbortMultipart cancels an R2 multipart upload and discards uploaded parts.
func (receiver *adapter) AbortMultipart(ctx context.Context, bucket, key, uploadID string) error {
	resolvedBucket, err := receiver.resolveBucket(bucket)
	if err != nil {
		return err
	}
	if err = requireKey(key); err != nil {
		return err
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return err
	}

	_, err = receiver.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket:   aws.String(resolvedBucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
	})
	return classifyError(err, "abort multipart", resolvedBucket, key)
}

// MultipartPut uploads reader by splitting it into parts automatically.
func (receiver *adapter) MultipartPut(ctx context.Context, bucket, key string, reader io.Reader, size int64, options *oss.MultipartPutOptions) error {
	return oss.UploadMultipart(ctx, receiver, bucket, key, reader, size, options)
}

// SignUploadPartURL builds a presigned PUT URL for one R2 multipart part.
func (receiver *adapter) SignUploadPartURL(ctx context.Context, bucket, key, uploadID string, partNumber int, expireSeconds int64) (string, error) {
	resolvedBucket, err := receiver.resolveBucket(bucket)
	if err != nil {
		return "", err
	}
	if err = requireKey(key); err != nil {
		return "", err
	}
	if err = oss.ValidateUploadID(uploadID); err != nil {
		return "", err
	}
	if err = oss.ValidatePartNumber(partNumber); err != nil {
		return "", err
	}
	if expireSeconds <= 0 || expireSeconds > maxPresignSeconds {
		return "", &oss.ErrInvalidConfig{Field: "Expire", Message: "must be between 1 and 604800 seconds"}
	}

	request, err := receiver.presignClient.PresignUploadPart(ctx, &s3.UploadPartInput{
		Bucket:     aws.String(resolvedBucket),
		Key:        aws.String(key),
		UploadId:   aws.String(uploadID),
		PartNumber: aws.Int32(int32(partNumber)),
	}, s3.WithPresignExpires(time.Duration(expireSeconds)*time.Second))
	if err != nil {
		return "", classifyError(err, "sign upload part", resolvedBucket, key)
	}
	return request.URL, nil
}

// sortedS3Parts copies parts, sorts them by PartNumber, and quotes ETags for S3.
func sortedS3Parts(parts []oss.CompletedPart) []types.CompletedPart {
	sortedParts := append([]oss.CompletedPart(nil), parts...)
	sort.Slice(sortedParts, func(left, right int) bool {
		return sortedParts[left].PartNumber < sortedParts[right].PartNumber
	})

	completedParts := make([]types.CompletedPart, 0, len(sortedParts))
	for _, part := range sortedParts {
		completedParts = append(completedParts, types.CompletedPart{
			ETag:       aws.String(quoteETag(part.ETag)),
			PartNumber: aws.Int32(int32(part.PartNumber)),
		})
	}
	return completedParts
}

// quoteETag wraps an ETag in quotes when the caller stored the unquoted form.
func quoteETag(etag string) string {
	normalized := oss.NormalizeETag(etag)
	if normalized == "" {
		return ""
	}
	return `"` + normalized + `"`
}
