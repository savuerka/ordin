//go:build integration

package framework

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func integrationStorage(t *testing.T) *S3Storage {
	t.Helper()
	cfg := S3Config{
		Endpoint:        getenv("S3_ENDPOINT", "localhost:19000"),
		AccessKeyID:     getenv("S3_ACCESS_KEY_ID", "minioadmin"),
		SecretAccessKey: getenv("S3_SECRET_ACCESS_KEY", "minioadmin"),
		Bucket:          getenv("S3_BUCKET", "ordin-integration"),
		Region:          "us-east-1",
		CreateBucket:    true,
	}
	storage, err := NewS3Storage(cfg)
	if err != nil {
		t.Skipf("minio not available: %v", err)
	}
	return storage
}

func TestIntegrationPresignPutRoundTrip(t *testing.T) {
	storage := integrationStorage(t)
	ctx := context.Background()
	key := "integration/presign-" + time.Now().Format("20060102150405.000000000") + ".txt"
	content := []byte("hello direct upload")

	// 1. Server issues a presigned PUT URL.
	url, err := storage.PresignPut(ctx, key, 15*time.Minute, WithContentType("text/plain"))
	if err != nil {
		t.Fatalf("PresignPut: %v", err)
	}

	// 2. Client uploads directly to S3, bypassing the app.
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("direct PUT: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("direct PUT: expected 200, got %d: %s", resp.StatusCode, body)
	}

	// 3. Server sees the object and its content matches.
	exists, err := storage.Exists(ctx, key)
	if err != nil || !exists {
		t.Fatalf("object must exist after upload: exists=%v err=%v", exists, err)
	}
	downloaded, err := storage.GetBytes(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(downloaded, content) {
		t.Fatalf("content mismatch: %q", downloaded)
	}

	// 4. Presigned GET URL works and expires.
	getURL, err := storage.URL(ctx, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	getResp, err := http.Get(getURL)
	if err != nil {
		t.Fatal(err)
	}
	defer getResp.Body.Close()
	body, _ := io.ReadAll(getResp.Body)
	if !bytes.Equal(body, content) {
		t.Fatalf("GET round trip mismatch: %q", body)
	}

	_ = storage.Delete(ctx, key)
}

func TestIntegrationPresignPutRejectsTraversal(t *testing.T) {
	storage := integrationStorage(t)
	if _, err := storage.PresignPut(context.Background(), "../escape.txt", time.Minute); err == nil {
		t.Fatal("path traversal key must be rejected")
	}
}

func TestIntegrationStorageContract(t *testing.T) {
	storage := integrationStorage(t)
	ctx := context.Background()
	key := "integration/contract.txt"

	if err := storage.PutBytes(ctx, key, []byte("v1")); err != nil {
		t.Fatal(err)
	}
	exists, err := storage.Exists(ctx, key)
	if err != nil || !exists {
		t.Fatalf("exists: %v %v", exists, err)
	}
	data, err := storage.GetBytes(ctx, key)
	if err != nil || string(data) != "v1" {
		t.Fatalf("get: %q %v", data, err)
	}
	if err := storage.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	exists, err = storage.Exists(ctx, key)
	if err != nil || exists {
		t.Fatalf("after delete: %v %v", exists, err)
	}

	url, err := storage.URL(ctx, key, time.Minute)
	if err != nil || !strings.Contains(url, "X-Amz-Expires=60") {
		t.Fatalf("presigned URL expiry: %q %v", url, err)
	}
}
