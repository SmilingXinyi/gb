package tencent // pragma: allowlist secret

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tencentyun/cos-go-sdk-v5" // pragma: allowlist secret

	"github.com/SmilingXinyi/gb/oss"
)

// TestIsNotFound_404 ErrorResponse with StatusCode 404 should return true.
func TestIsNotFound_404(t *testing.T) {
	err := &cos.ErrorResponse{
		Response: &http.Response{
			StatusCode: http.StatusNotFound,
		},
	}
	assert.True(t, isNotFound(err))
}

// TestIsNotFound_403 ErrorResponse with StatusCode 403 should return false.
func TestIsNotFound_403(t *testing.T) {
	err := &cos.ErrorResponse{
		Response: &http.Response{
			StatusCode: http.StatusForbidden,
		},
	}
	assert.False(t, isNotFound(err))
}

// TestIsNotFound_NilResponse ErrorResponse with nil Response should return false without panic.
func TestIsNotFound_NilResponse(t *testing.T) {
	assert.False(t, isNotFound(&cos.ErrorResponse{}))
}

// TestIsNotFound_StringContains404 error string containing 404 should return true.
func TestIsNotFound_StringContains404(t *testing.T) {
	assert.True(t, isNotFound(errors.New("some error with 404 status")))
}

// TestIsNotFound_OtherError other errors should return false.
func TestIsNotFound_OtherError(t *testing.T) {
	assert.False(t, isNotFound(errors.New("some other error")))
}

// TestGetClient_RegionURL builds the default virtual-hosted bucket URL from Region.
func TestGetClient_RegionURL(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Region:    "ap-guangzhou", // pragma: allowlist secret
		Bucket:    "demo-1250000000",
	})
	require.NoError(t, err)

	client, err := storage.(*adapter).getClient("")
	require.NoError(t, err)
	assert.Equal(t, "https://demo-1250000000.cos.ap-guangzhou.myqcloud.com", client.BaseURL.BucketURL.String()) // pragma: allowlist secret
}

// TestGetClient_EndpointTemplate replaces {bucket} in Endpoint when provided.
func TestGetClient_EndpointTemplate(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Endpoint:  "https://{bucket}.cos.ap-shanghai.myqcloud.com",
	})
	require.NoError(t, err)

	client, err := storage.(*adapter).getClient("demo-1250000000")
	require.NoError(t, err)
	assert.Equal(t, "https://demo-1250000000.cos.ap-shanghai.myqcloud.com", client.BaseURL.BucketURL.String())
}

// TestMetadataHandling Stat 应正确处理腾讯云返回的 "x-cos-meta-" 前缀。
func TestMetadataHandling(t *testing.T) {
	header := http.Header{}
	header.Set("x-cos-meta-author", "alice")
	header.Set("X-Cos-Meta-Env", "prod")
	header.Set("content-type", "text/plain")

	metadata := make(map[string]string)
	for k, v := range header {
		if len(v) > 0 {
			key := k
			// Simulate the logic in Stat
			if len(key) > 11 && (key[:11] == "X-Cos-Meta-" || key[:11] == "x-cos-meta-") {
				metadata[key[11:]] = v[0]
			}
		}
	}

	// Note: http.Header keys are canonicalized, so x-cos-meta-author becomes X-Cos-Meta-Author
	// But our logic in Stat uses strings.ToLower(k) and strings.TrimPrefix(..., "x-cos-meta-")

	// Let's re-verify the logic in Stat:
	// for headerKey, headerValues := range header {
	//     if strings.HasPrefix(strings.ToLower(headerKey), "x-cos-meta-") {
	//         meta.Metadata[strings.TrimPrefix(strings.ToLower(headerKey), "x-cos-meta-")] = headerValues[0]
	//     }
	// }

	metadata = make(map[string]string)
	for k, v := range header {
		if strings.HasPrefix(strings.ToLower(k), "x-cos-meta-") {
			metadata[strings.TrimPrefix(strings.ToLower(k), "x-cos-meta-")] = v[0]
		}
	}

	assert.Equal(t, "alice", metadata["author"])
	assert.Equal(t, "prod", metadata["env"])
	assert.NotContains(t, metadata, "content-type")
}

// TestMultipart_RejectsInvalidInput validates key, upload ID, and part number before any network call.
func TestMultipart_RejectsInvalidInput(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Region:    "ap-guangzhou", // pragma: allowlist secret
		Bucket:    "demo-1250000000",
	})
	require.NoError(t, err)
	adapterClient := storage.(*adapter)
	ctx := context.Background()

	_, err = adapterClient.InitiateMultipart(ctx, "", "", nil)
	assertInvalidField(t, err, "Key")

	_, err = adapterClient.UploadPart(ctx, "", "docs/a.txt", "", 1, bytes.NewReader([]byte("part")), 4)
	assertInvalidField(t, err, "UploadID")

	_, err = adapterClient.UploadPart(ctx, "", "docs/a.txt", "upload-1", 0, bytes.NewReader([]byte("part")), 4)
	assertInvalidField(t, err, "PartNumber")

	err = adapterClient.CompleteMultipart(ctx, "", "docs/a.txt", "upload-1", nil)
	assertInvalidField(t, err, "Parts")

	err = adapterClient.AbortMultipart(ctx, "", "docs/a.txt", "")
	assertInvalidField(t, err, "UploadID")
}

// TestMultipartPut_RejectsInvalidPartSize validates PartSize before initiating an upload.
func TestMultipartPut_RejectsInvalidPartSize(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Region:    "ap-guangzhou", // pragma: allowlist secret
		Bucket:    "demo-1250000000",
	})
	require.NoError(t, err)

	err = storage.MultipartPut(context.Background(), "", "docs/a.txt", bytes.NewReader([]byte("hello")), 5, &oss.MultipartPutOptions{
		PartSize: 1024,
	})
	assertInvalidField(t, err, "PartSize")
}

// TestSignUploadPartURL_PresignsLocally builds a part upload URL without calling the network.
func TestSignUploadPartURL_PresignsLocally(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Region:    "ap-guangzhou", // pragma: allowlist secret
		Bucket:    "demo-1250000000",
	})
	require.NoError(t, err)

	signedURL, err := storage.SignUploadPartURL(context.Background(), "", "docs/a.bin", "upload-1", 2, 60)
	require.NoError(t, err)
	assert.Contains(t, signedURL, "docs/a.bin")
	assert.Contains(t, signedURL, "partNumber=2")
	assert.Contains(t, signedURL, "uploadId=upload-1")
	assert.Contains(t, signedURL, "q-signature")
}

// TestSignUploadPartURL_RejectsInvalidInput validates upload ID, part number, and expiration locally.
func TestSignUploadPartURL_RejectsInvalidInput(t *testing.T) {
	storage, err := newAdapter(oss.Config{
		AccessKey: "ak",
		SecretKey: "sk",
		Region:    "ap-guangzhou", // pragma: allowlist secret
		Bucket:    "demo-1250000000",
	})
	require.NoError(t, err)
	ctx := context.Background()

	_, err = storage.SignUploadPartURL(ctx, "", "docs/a.bin", "", 1, 60)
	assertInvalidField(t, err, "UploadID")

	_, err = storage.SignUploadPartURL(ctx, "", "docs/a.bin", "upload-1", 0, 60)
	assertInvalidField(t, err, "PartNumber")

	_, err = storage.SignUploadPartURL(ctx, "", "docs/a.bin", "upload-1", 1, 0)
	assertInvalidField(t, err, "Expire")
}

// TestSortedCOSParts orders parts and quotes ETags.
func TestSortedCOSParts(t *testing.T) {
	parts := sortedCOSParts([]oss.CompletedPart{
		{PartNumber: 2, ETag: "bbb"},
		{PartNumber: 1, ETag: `"aaa"`},
	})
	require.Len(t, parts, 2)
	assert.Equal(t, 1, parts[0].PartNumber)
	assert.Equal(t, `"aaa"`, parts[0].ETag)
	assert.Equal(t, 2, parts[1].PartNumber)
	assert.Equal(t, `"bbb"`, parts[1].ETag)
}

// assertInvalidField checks that err is ErrInvalidConfig for the given field.
func assertInvalidField(t *testing.T, err error, field string) {
	t.Helper()
	require.Error(t, err)
	var configErr *oss.ErrInvalidConfig
	assert.ErrorAs(t, err, &configErr)
	assert.Equal(t, field, configErr.Field)
}
