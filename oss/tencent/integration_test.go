package tencent_test // pragma: allowlist secret

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SmilingXinyi/gb/oss"
)

// testKey 生成带前缀的对象 key，与业务数据隔离，方便批量清理。
func testKey(name string) string {
	return fmt.Sprintf("oss-test/%s", name)
}

// TestIntegration_PutAndGet 上传后下载，验证内容一致。
func TestIntegration_PutAndGet(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("put-get.txt")
	content := []byte("hello, tencent cos!") // pragma: allowlist secret

	err := client.Put(ctx, "", key,
		bytes.NewReader(content), int64(len(content)),
		&oss.PutOptions{
			ContentType: "text/plain",
			Metadata:    map[string]string{"test-case": "put-and-get"},
		},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Delete(ctx, "", key) })

	rc, err := client.Get(ctx, "", key)
	require.NoError(t, err)
	defer rc.Close()

	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// TestIntegration_Stat 上传后获取元信息，验证 Size、ContentType、ETag、LastModified 字段。
func TestIntegration_Stat(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("stat.txt")
	content := []byte("stat test content")

	err := client.Put(ctx, "", key,
		bytes.NewReader(content), int64(len(content)),
		&oss.PutOptions{ContentType: "text/plain"},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Delete(ctx, "", key) })

	meta, err := client.Stat(ctx, "", key)
	require.NoError(t, err)

	assert.Equal(t, key, meta.Key)
	assert.Equal(t, int64(len(content)), meta.Size)
	assert.Equal(t, "text/plain", meta.ContentType)
	assert.NotEmpty(t, meta.ETag)
	assert.False(t, meta.LastModified.IsZero())
}

// TestIntegration_StatNotFound 对不存在的对象调用 Stat，应返回 ErrObjectNotFound。
func TestIntegration_StatNotFound(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	_, err := client.Stat(ctx, "", testKey("__not_exist_object_xyz__.txt"))
	require.Error(t, err)

	var notFound *oss.ErrObjectNotFound
	assert.ErrorAs(t, err, &notFound)
}

// TestIntegration_GetNotFound 对不存在的对象调用 Get，应返回 ErrObjectNotFound。
func TestIntegration_GetNotFound(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	_, err := client.Get(ctx, "", testKey("__not_exist_object_xyz__.txt"))
	require.Error(t, err)

	var notFound *oss.ErrObjectNotFound
	assert.ErrorAs(t, err, &notFound)
}

// TestIntegration_Delete 上传后删除，再 Stat 应返回 ErrObjectNotFound。
func TestIntegration_Delete(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("delete.txt")
	err := client.Put(ctx, "", key,
		bytes.NewReader([]byte("to be deleted")), 13, nil,
	)
	require.NoError(t, err)

	require.NoError(t, client.Delete(ctx, "", key))

	_, err = client.Stat(ctx, "", key)
	var notFound *oss.ErrObjectNotFound
	assert.ErrorAs(t, err, &notFound)
}

// TestIntegration_List 上传多个对象后列举，验证结果中包含所有已上传的 key。
func TestIntegration_List(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	keys := []string{
		testKey("list/a.txt"),
		testKey("list/b.txt"),
		testKey("list/c.txt"),
	}
	for _, k := range keys {
		err := client.Put(ctx, "", k, bytes.NewReader([]byte(k)), int64(len(k)), nil)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		for _, k := range keys {
			_ = client.Delete(ctx, "", k)
		}
	})

	result, err := client.List(ctx, "", testKey("list/"), &oss.ListOptions{MaxKeys: 100})
	require.NoError(t, err)
	require.False(t, result.IsTruncated, "expected all objects returned in one page")

	got := make(map[string]bool, len(result.Objects))
	for _, obj := range result.Objects {
		got[obj.Key] = true
	}
	for _, k := range keys {
		assert.True(t, got[k], "key %q missing from list result", k)
	}
}

// TestIntegration_ListWithDelimiter 使用 Delimiter 列举，验证 CommonPrefixes 模拟目录。
func TestIntegration_ListWithDelimiter(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	// 上传两个"子目录"下的文件
	keys := []string{
		testKey("listdir/dira/1.txt"),
		testKey("listdir/dira/2.txt"),
		testKey("listdir/dirb/1.txt"),
	}
	for _, k := range keys {
		err := client.Put(ctx, "", k, bytes.NewReader([]byte(k)), int64(len(k)), nil)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		for _, k := range keys {
			_ = client.Delete(ctx, "", k)
		}
	})

	result, err := client.List(ctx, "", testKey("listdir/"), &oss.ListOptions{
		Delimiter: "/",
		MaxKeys:   100,
	})
	require.NoError(t, err)

	// 应有 2 个公共前缀（dira/ dirb/），不直接返回文件
	assert.Len(t, result.CommonPrefixes, 2)
	assert.Empty(t, result.Objects)
}

// TestIntegration_SignURL 生成预签名下载 URL，验证非空且包含对象 key。
func TestIntegration_SignURL(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("sign-url.txt")
	content := []byte("sign url test")
	err := client.Put(ctx, "", key, bytes.NewReader(content), int64(len(content)), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Delete(ctx, "", key) })

	url, err := client.SignURL(ctx, "", key, "GET", 3600)
	require.NoError(t, err)
	assert.NotEmpty(t, url)
	assert.Contains(t, url, key)
}

// TestIntegration_Copy 服务端复制对象，验证目标对象内容与源一致。
func TestIntegration_Copy(t *testing.T) {
	client, cfg := newTestClient(t)
	ctx := context.Background()

	srcKey := testKey("copy-src.txt")
	dstKey := testKey("copy-dst.txt")
	content := []byte("copy source content")

	err := client.Put(ctx, "", srcKey, bytes.NewReader(content), int64(len(content)), nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Delete(ctx, "", srcKey)
		_ = client.Delete(ctx, "", dstKey)
	})

	err = client.Copy(ctx, cfg.Bucket, srcKey, cfg.Bucket, dstKey)
	require.NoError(t, err)

	rc, err := client.Get(ctx, "", dstKey)
	require.NoError(t, err)
	defer rc.Close()

	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// TestIntegration_MultipartUpload uploads two parts, completes the object, and checks the assembled bytes.
func TestIntegration_MultipartUpload(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("multipart.bin")
	firstPart := bytes.Repeat([]byte("a"), 5*1024*1024)
	secondPart := []byte("tail")
	content := append(append([]byte{}, firstPart...), secondPart...)

	uploadID, err := client.InitiateMultipart(ctx, "", key, &oss.PutOptions{ContentType: "application/octet-stream"})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.AbortMultipart(ctx, "", key, uploadID)
		_ = client.Delete(ctx, "", key)
	})

	firstETag, err := client.UploadPart(ctx, "", key, uploadID, 1, bytes.NewReader(firstPart), int64(len(firstPart)))
	require.NoError(t, err)
	secondETag, err := client.UploadPart(ctx, "", key, uploadID, 2, bytes.NewReader(secondPart), int64(len(secondPart)))
	require.NoError(t, err)

	err = client.CompleteMultipart(ctx, "", key, uploadID, []oss.CompletedPart{
		{PartNumber: 2, ETag: secondETag},
		{PartNumber: 1, ETag: firstETag},
	})
	require.NoError(t, err)

	reader, err := client.Get(ctx, "", key)
	require.NoError(t, err)
	defer reader.Close()
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// TestIntegration_AbortMultipart aborts an upload so a later complete fails.
func TestIntegration_AbortMultipart(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("multipart-abort.bin")
	uploadID, err := client.InitiateMultipart(ctx, "", key, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Delete(ctx, "", key) })

	_, err = client.UploadPart(ctx, "", key, uploadID, 1, bytes.NewReader([]byte("partial")), 7)
	require.NoError(t, err)
	require.NoError(t, client.AbortMultipart(ctx, "", key, uploadID))

	err = client.CompleteMultipart(ctx, "", key, uploadID, []oss.CompletedPart{
		{PartNumber: 1, ETag: "unused"},
	})
	require.Error(t, err)
}

// TestIntegration_MultipartPut uploads an object larger than one default part and checks the bytes.
func TestIntegration_MultipartPut(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("multipart-put.bin")
	content := bytes.Repeat([]byte("m"), int(oss.DefaultMultipartPartSize)+32)
	err := client.MultipartPut(ctx, "", key, bytes.NewReader(content), int64(len(content)), &oss.MultipartPutOptions{
		PutOptions: oss.PutOptions{ContentType: "application/octet-stream"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Delete(ctx, "", key) })

	reader, err := client.Get(ctx, "", key)
	require.NoError(t, err)
	defer reader.Close()
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// TestIntegration_SignUploadPartURL uploads parts through presigned PUT URLs and completes the object.
func TestIntegration_SignUploadPartURL(t *testing.T) {
	client, _ := newTestClient(t)
	ctx := context.Background()

	key := testKey("multipart-presign.bin")
	firstPart := bytes.Repeat([]byte("a"), 5*1024*1024)
	secondPart := []byte("tail")
	content := append(append([]byte{}, firstPart...), secondPart...)

	uploadID, err := client.InitiateMultipart(ctx, "", key, &oss.PutOptions{ContentType: "application/octet-stream"})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.AbortMultipart(ctx, "", key, uploadID)
		_ = client.Delete(ctx, "", key)
	})

	firstETag := putPresignedPart(t, client, key, uploadID, 1, firstPart)
	secondETag := putPresignedPart(t, client, key, uploadID, 2, secondPart)
	err = client.CompleteMultipart(ctx, "", key, uploadID, []oss.CompletedPart{
		{PartNumber: 1, ETag: firstETag},
		{PartNumber: 2, ETag: secondETag},
	})
	require.NoError(t, err)

	reader, err := client.Get(ctx, "", key)
	require.NoError(t, err)
	defer reader.Close()
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// putPresignedPart signs one part URL, PUTs the bytes, and returns the unquoted ETag.
func putPresignedPart(t *testing.T, client oss.Storage, key, uploadID string, partNumber int, payload []byte) string {
	t.Helper()
	signedURL, err := client.SignUploadPartURL(context.Background(), "", key, uploadID, partNumber, 600)
	require.NoError(t, err)

	request, err := http.NewRequest(http.MethodPut, signedURL, bytes.NewReader(payload))
	require.NoError(t, err)
	request.ContentLength = int64(len(payload))

	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)
	etag := oss.NormalizeETag(response.Header.Get("ETag"))
	require.NotEmpty(t, etag)
	return etag
}
