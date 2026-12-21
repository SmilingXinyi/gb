package oss

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
)

const (
	// DefaultMultipartPartSize is the default MultipartPut chunk size (8 MiB).
	DefaultMultipartPartSize int64 = 8 << 20

	// MinMultipartPartSize is the smallest explicit MultipartPut part size (5 MiB).
	// It satisfies Cloudflare R2's minimum non-final part size.
	MinMultipartPartSize int64 = 5 << 20

	// MaxMultipartPartSize is the largest MultipartPut part size (5 GiB).
	MaxMultipartPartSize int64 = 5 << 30

	// MaxMultipartParts is the maximum number of parts in one multipart upload.
	MaxMultipartParts = 10000

	// MinPartNumber is the smallest valid multipart part number.
	MinPartNumber = 1

	// MaxPartNumber is the largest valid multipart part number.
	MaxPartNumber = 10000
)

// NormalizeETag removes surrounding quotes from an ETag value.
func NormalizeETag(etag string) string {
	return strings.Trim(etag, `"`)
}

// ValidateUploadID reports ErrInvalidConfig when uploadID is empty.
func ValidateUploadID(uploadID string) error {
	if uploadID == "" {
		return &ErrInvalidConfig{Field: "UploadID", Message: "required"}
	}
	return nil
}

// ValidatePartNumber reports ErrInvalidConfig when partNumber is outside 1-10000.
func ValidatePartNumber(partNumber int) error {
	if partNumber < MinPartNumber || partNumber > MaxPartNumber {
		return &ErrInvalidConfig{Field: "PartNumber", Message: "must be between 1 and 10000"}
	}
	return nil
}

// ValidateCompletedParts reports ErrInvalidConfig when parts is empty or contains invalid entries.
func ValidateCompletedParts(parts []CompletedPart) error {
	if len(parts) == 0 {
		return &ErrInvalidConfig{Field: "Parts", Message: "required"}
	}
	for _, part := range parts {
		if err := ValidatePartNumber(part.PartNumber); err != nil {
			return err
		}
		if NormalizeETag(part.ETag) == "" {
			return &ErrInvalidConfig{Field: "ETag", Message: "required"}
		}
	}
	return nil
}

// UploadMultipart splits reader into parts and uploads them with storage's low-level multipart methods.
// Adapters call this from MultipartPut so COS and R2 share one chunking implementation.
func UploadMultipart(ctx context.Context, storage Storage, bucket, key string, reader io.Reader, size int64, options *MultipartPutOptions) error {
	if reader == nil {
		return &ErrInvalidConfig{Field: "Reader", Message: "required"}
	}

	partSize, err := resolveMultipartPartSize(size, options)
	if err != nil {
		return err
	}

	var putOptions *PutOptions
	if options != nil {
		putOptions = &options.PutOptions
	}

	uploadID, err := storage.InitiateMultipart(ctx, bucket, key, putOptions)
	if err != nil {
		return err
	}

	completedParts, err := uploadMultipartParts(ctx, storage, bucket, key, uploadID, reader, partSize)
	if err != nil {
		_ = storage.AbortMultipart(ctx, bucket, key, uploadID)
		return err
	}

	if err = storage.CompleteMultipart(ctx, bucket, key, uploadID, completedParts); err != nil {
		_ = storage.AbortMultipart(ctx, bucket, key, uploadID)
		return err
	}
	return nil
}

// resolveMultipartPartSize returns the chunk size for MultipartPut.
// When objectSize is known and the current part size would exceed 10000 parts,
// the part size is increased up to 5 GiB.
func resolveMultipartPartSize(objectSize int64, options *MultipartPutOptions) (int64, error) {
	partSize := DefaultMultipartPartSize
	if options != nil && options.PartSize != 0 {
		if options.PartSize < MinMultipartPartSize || options.PartSize > MaxMultipartPartSize {
			return 0, &ErrInvalidConfig{Field: "PartSize", Message: "must be between 5 MiB and 5 GiB"}
		}
		partSize = options.PartSize
	}

	if objectSize > 0 {
		partCount := (objectSize + partSize - 1) / partSize
		if partCount > MaxMultipartParts {
			partSize = (objectSize + MaxMultipartParts - 1) / MaxMultipartParts
			if partSize > MaxMultipartPartSize {
				return 0, &ErrInvalidConfig{Field: "PartSize", Message: "object is too large for 10000 parts"}
			}
		}
	}
	return partSize, nil
}

// uploadMultipartParts reads reader sequentially and uploads each chunk as one part.
// An empty reader still uploads a single empty last part so CompleteMultipart can succeed.
func uploadMultipartParts(ctx context.Context, storage Storage, bucket, key, uploadID string, reader io.Reader, partSize int64) ([]CompletedPart, error) {
	buffer := make([]byte, partSize)
	completedParts := make([]CompletedPart, 0)
	partNumber := 1

	for {
		bytesRead, readErr := io.ReadFull(reader, buffer)
		if bytesRead > 0 || (len(completedParts) == 0 && (readErr == io.EOF || readErr == io.ErrUnexpectedEOF)) {
			if partNumber > MaxMultipartParts {
				return nil, fmt.Errorf("oss: multipart upload exceeded %d parts", MaxMultipartParts)
			}
			etag, uploadErr := storage.UploadPart(ctx, bucket, key, uploadID, partNumber, bytes.NewReader(buffer[:bytesRead]), int64(bytesRead))
			if uploadErr != nil {
				return nil, uploadErr
			}
			completedParts = append(completedParts, CompletedPart{
				PartNumber: partNumber,
				ETag:       etag,
			})
			partNumber++
		}

		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			return completedParts, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}
