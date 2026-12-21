package oss

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStorage records multipart calls for UploadMultipart unit tests.
type fakeStorage struct {
	initiated     bool
	aborted       bool
	completed     bool
	completeParts []CompletedPart
	uploaded      [][]byte
	failPart      int
	failComplete  bool
}

func (storage *fakeStorage) Put(context.Context, string, string, io.Reader, int64, *PutOptions) error {
	return nil
}
func (storage *fakeStorage) Get(context.Context, string, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(nil)), nil
}
func (storage *fakeStorage) Delete(context.Context, string, string) error { return nil }
func (storage *fakeStorage) Stat(context.Context, string, string) (*ObjectMeta, error) {
	return &ObjectMeta{}, nil
}
func (storage *fakeStorage) List(context.Context, string, string, *ListOptions) (*ListResult, error) {
	return &ListResult{}, nil
}
func (storage *fakeStorage) SignURL(context.Context, string, string, string, int64) (string, error) {
	return "", nil
}
func (storage *fakeStorage) Copy(context.Context, string, string, string, string) error {
	return nil
}
func (storage *fakeStorage) InitiateMultipart(context.Context, string, string, *PutOptions) (string, error) {
	storage.initiated = true
	return "upload-1", nil
}
func (storage *fakeStorage) UploadPart(_ context.Context, _, _, _ string, partNumber int, reader io.Reader, _ int64) (string, error) {
	if storage.failPart == partNumber {
		return "", errors.New("upload part failed")
	}
	payload, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	storage.uploaded = append(storage.uploaded, payload)
	return "etag-" + string(rune('0'+partNumber)), nil
}
func (storage *fakeStorage) CompleteMultipart(_ context.Context, _, _, _ string, parts []CompletedPart) error {
	if storage.failComplete {
		return errors.New("complete failed")
	}
	storage.completed = true
	storage.completeParts = append([]CompletedPart(nil), parts...)
	return nil
}
func (storage *fakeStorage) AbortMultipart(context.Context, string, string, string) error {
	storage.aborted = true
	return nil
}
func (storage *fakeStorage) MultipartPut(ctx context.Context, bucket, key string, reader io.Reader, size int64, opts *MultipartPutOptions) error {
	return UploadMultipart(ctx, storage, bucket, key, reader, size, opts)
}
func (storage *fakeStorage) SignUploadPartURL(context.Context, string, string, string, int, int64) (string, error) {
	return "", nil
}

// TestResolveMultipartPartSize_Default uses 8 MiB when PartSize is omitted.
func TestResolveMultipartPartSize_Default(t *testing.T) {
	partSize, err := resolveMultipartPartSize(1024, nil)
	require.NoError(t, err)
	assert.Equal(t, DefaultMultipartPartSize, partSize)
}

// TestResolveMultipartPartSize_Custom keeps an explicit valid PartSize.
func TestResolveMultipartPartSize_Custom(t *testing.T) {
	partSize, err := resolveMultipartPartSize(1024, &MultipartPutOptions{PartSize: MinMultipartPartSize})
	require.NoError(t, err)
	assert.Equal(t, MinMultipartPartSize, partSize)
}

// TestResolveMultipartPartSize_RejectsInvalid rejects PartSize outside 5 MiB to 5 GiB.
func TestResolveMultipartPartSize_RejectsInvalid(t *testing.T) {
	_, err := resolveMultipartPartSize(1024, &MultipartPutOptions{PartSize: MinMultipartPartSize - 1})
	require.Error(t, err)
	var configErr *ErrInvalidConfig
	assert.ErrorAs(t, err, &configErr)
	assert.Equal(t, "PartSize", configErr.Field)

	_, err = resolveMultipartPartSize(1024, &MultipartPutOptions{PartSize: MaxMultipartPartSize + 1})
	require.Error(t, err)
	assert.ErrorAs(t, err, &configErr)
}

// TestResolveMultipartPartSize_GrowsWhenPartCountExceedsLimit increases PartSize so the object fits in 10000 parts.
func TestResolveMultipartPartSize_GrowsWhenPartCountExceedsLimit(t *testing.T) {
	objectSize := MinMultipartPartSize*MaxMultipartParts + 1
	partSize, err := resolveMultipartPartSize(objectSize, &MultipartPutOptions{PartSize: MinMultipartPartSize})
	require.NoError(t, err)
	assert.Greater(t, partSize, MinMultipartPartSize)
	partCount := (objectSize + partSize - 1) / partSize
	assert.LessOrEqual(t, partCount, int64(MaxMultipartParts))
}

// TestResolveMultipartPartSize_RejectsOversizedObject fails when even 5 GiB parts cannot stay within 10000 parts.
func TestResolveMultipartPartSize_RejectsOversizedObject(t *testing.T) {
	objectSize := MaxMultipartPartSize*MaxMultipartParts + 1
	_, err := resolveMultipartPartSize(objectSize, nil)
	require.Error(t, err)
	var configErr *ErrInvalidConfig
	assert.ErrorAs(t, err, &configErr)
	assert.Equal(t, "PartSize", configErr.Field)
}

// TestUploadMultipart_DefaultPartSize splits a payload larger than 8 MiB into two parts.
func TestUploadMultipart_DefaultPartSize(t *testing.T) {
	storage := &fakeStorage{}
	payload := bytes.Repeat([]byte("a"), int(DefaultMultipartPartSize)+16)

	err := UploadMultipart(context.Background(), storage, "bucket", "key", bytes.NewReader(payload), int64(len(payload)), nil)
	require.NoError(t, err)
	assert.True(t, storage.initiated)
	assert.True(t, storage.completed)
	assert.False(t, storage.aborted)
	require.Len(t, storage.uploaded, 2)
	assert.Equal(t, int(DefaultMultipartPartSize), len(storage.uploaded[0]))
	assert.Equal(t, 16, len(storage.uploaded[1]))
	assert.Equal(t, payload, append(storage.uploaded[0], storage.uploaded[1]...))
}

// TestUploadMultipart_CustomPartSize splits with an explicit 5 MiB chunk size.
func TestUploadMultipart_CustomPartSize(t *testing.T) {
	storage := &fakeStorage{}
	payload := bytes.Repeat([]byte("b"), int(MinMultipartPartSize)+8)

	err := UploadMultipart(context.Background(), storage, "bucket", "key", bytes.NewReader(payload), int64(len(payload)), &MultipartPutOptions{
		PartSize: MinMultipartPartSize,
	})
	require.NoError(t, err)
	require.Len(t, storage.uploaded, 2)
	assert.Equal(t, int(MinMultipartPartSize), len(storage.uploaded[0]))
	assert.Equal(t, 8, len(storage.uploaded[1]))
}

// TestUploadMultipart_EmptyObject uploads one empty last part.
func TestUploadMultipart_EmptyObject(t *testing.T) {
	storage := &fakeStorage{}
	err := UploadMultipart(context.Background(), storage, "bucket", "key", bytes.NewReader(nil), 0, nil)
	require.NoError(t, err)
	require.Len(t, storage.uploaded, 1)
	assert.Empty(t, storage.uploaded[0])
	assert.True(t, storage.completed)
}

// TestUploadMultipart_AbortsOnPartFailure aborts the upload when a part fails.
func TestUploadMultipart_AbortsOnPartFailure(t *testing.T) {
	storage := &fakeStorage{failPart: 2}
	payload := bytes.Repeat([]byte("c"), int(DefaultMultipartPartSize)+4)

	err := UploadMultipart(context.Background(), storage, "bucket", "key", bytes.NewReader(payload), int64(len(payload)), nil)
	require.Error(t, err)
	assert.True(t, storage.aborted)
	assert.False(t, storage.completed)
}

// TestUploadMultipart_AbortsOnCompleteFailure aborts the upload when CompleteMultipart fails.
func TestUploadMultipart_AbortsOnCompleteFailure(t *testing.T) {
	storage := &fakeStorage{failComplete: true}
	err := UploadMultipart(context.Background(), storage, "bucket", "key", bytes.NewReader([]byte("hello")), 5, nil)
	require.Error(t, err)
	assert.True(t, storage.aborted)
	assert.False(t, storage.completed)
}

// TestUploadMultipart_RejectsNilReader returns ErrInvalidConfig.
func TestUploadMultipart_RejectsNilReader(t *testing.T) {
	err := UploadMultipart(context.Background(), &fakeStorage{}, "bucket", "key", nil, 0, nil)
	require.Error(t, err)
	var configErr *ErrInvalidConfig
	assert.ErrorAs(t, err, &configErr)
	assert.Equal(t, "Reader", configErr.Field)
}
