// SPDX-License-Identifier: Apache-2.0

package objects

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3Options locate the bucket. Credentials come from the SDK's standard chain (environment
// variables, shared files, instance role), never from the server's own settings.
type S3Options struct {
	Endpoint       string // server-side endpoint; empty for the default service endpoint
	PublicEndpoint string // the endpoint agents dial, which presigned URLs sign; empty for Endpoint
	Bucket         string
	Region         string
}

// S3 is the Store of an S3-compatible service.
type S3 struct {
	bucket  string
	client  *s3.Client
	presign *s3.PresignClient
}

// NewS3 builds the client. It makes no request.
func NewS3(ctx context.Context, o S3Options) (*S3, error) {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(o.Region))
	if err != nil {
		return nil, fmt.Errorf("object store: %w", err)
	}
	client := newClient(cfg, o.Endpoint)
	signer := client
	if o.PublicEndpoint != "" && o.PublicEndpoint != o.Endpoint {
		// A presigned URL signs its host, so it must name the host the agents dial.
		signer = newClient(cfg, o.PublicEndpoint)
	}
	return &S3{bucket: o.Bucket, client: client, presign: s3.NewPresignClient(signer)}, nil
}

func newClient(cfg aws.Config, endpoint string) *s3.Client {
	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = true
		// Checksum headers only when an operation requires them: not every S3-compatible store
		// knows the newer ones.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
}

func expires(ttl time.Duration) func(*s3.PresignOptions) {
	return func(o *s3.PresignOptions) { o.Expires = ttl }
}

// PresignPut signs Content-Length too, so the store refuses a body of another size.
func (s *S3) PresignPut(ctx context.Context, key string, size int64, ttl time.Duration) (string, error) {
	r, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, ContentLength: aws.Int64(size),
	}, expires(ttl))
	if err != nil {
		return "", fmt.Errorf("object store: presign upload: %w", err)
	}
	return r.URL, nil
}

func (s *S3) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	r, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}, expires(ttl))
	if err != nil {
		return "", fmt.Errorf("object store: presign download: %w", err)
	}
	return r.URL, nil
}

// PresignPutAs signs the Content-Type too, so the uploader must send it.
func (s *S3) PresignPutAs(ctx context.Context, key string, size int64, contentType string, ttl time.Duration) (string, error) {
	r, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, ContentLength: aws.Int64(size), ContentType: &contentType,
	}, expires(ttl))
	if err != nil {
		return "", fmt.Errorf("object store: presign upload: %w", err)
	}
	return r.URL, nil
}

// PresignGetAs makes the store answer with Content-Disposition: attachment, so a browser saves the
// object as filename.
func (s *S3) PresignGetAs(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	r, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key, ResponseContentDisposition: &disposition}, expires(ttl))
	if err != nil {
		return "", fmt.Errorf("object store: presign download: %w", err)
	}
	return r.URL, nil
}

func (s *S3) Size(ctx context.Context, key string) (int64, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		if notFound(err) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("object store: size of %s: %w", key, err)
	}
	return aws.ToInt64(out.ContentLength), nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil && !notFound(err) {
		return fmt.Errorf("object store: delete %s: %w", key, err)
	}
	return nil
}

// Put writes data under key through the server-side endpoint.
func (s *S3) Put(ctx context.Context, key string, data []byte) error {
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, Body: bytes.NewReader(data),
		ContentLength: aws.Int64(int64(len(data)))}); err != nil {
		return fmt.Errorf("object store: put %s: %w", key, err)
	}
	return nil
}

// Get opens key through the server-side endpoint; a missing key returns ErrNotFound.
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		if notFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("object store: get %s: %w", key, err)
	}
	return out.Body, nil
}

// EnsureBucket creates the bucket unless it exists. The server does not call it: an operator
// creates the bucket; tests and local stacks use it.
func (s *S3) EnsureBucket(ctx context.Context) error {
	_, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &s.bucket})
	var api smithy.APIError
	if err != nil && errors.As(err, &api) {
		switch api.ErrorCode() {
		case "BucketAlreadyOwnedByYou", "BucketAlreadyExists":
			return nil
		}
	}
	return err
}

// notFound reports a 404 answer: HEAD answers carry no error code, only the status.
func notFound(err error) bool {
	var api smithy.APIError
	if errors.As(err, &api) && (api.ErrorCode() == "NotFound" || api.ErrorCode() == "NoSuchKey") {
		return true
	}
	var status interface{ HTTPStatusCode() int }
	return errors.As(err, &status) && status.HTTPStatusCode() == 404
}

// partSize is the size of each part Upload sends but the last; S3 needs at least 5 MiB.
// shortcut: fixed 8 MiB parts cap an upload at 10 000 parts, about 80 GB, size parts from an expected size when a database grows past that (TD-273)
const partSize = 8 << 20

// Upload streams r to key as a multipart upload and returns the bytes written. Only a nil error
// from r completes the upload: any error aborts it, so a cut-off stream leaves no object.
func (s *S3) Upload(ctx context.Context, key string, r io.Reader) (int64, error) {
	up, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return 0, fmt.Errorf("object store: upload %s: %w", key, err)
	}
	size, err := s.parts(ctx, key, up.UploadId, r)
	if err != nil {
		_, _ = s.client.AbortMultipartUpload(context.WithoutCancel(ctx), &s3.AbortMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: up.UploadId})
		return 0, err
	}
	return size, nil
}

func (s *S3) parts(ctx context.Context, key string, id *string, r io.Reader) (int64, error) {
	var done []types.CompletedPart
	var size int64
	buf := make([]byte, partSize)
	for n := int32(1); ; n++ {
		k, err := io.ReadFull(r, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return 0, err
		}
		last := err != nil
		if k > 0 || len(done) == 0 {
			out, err := s.client.UploadPart(ctx, &s3.UploadPartInput{Bucket: &s.bucket, Key: &key, UploadId: id, PartNumber: aws.Int32(n),
				Body: bytes.NewReader(buf[:k]), ContentLength: aws.Int64(int64(k))})
			if err != nil {
				return 0, fmt.Errorf("object store: upload %s part %d: %w", key, n, err)
			}
			done = append(done, types.CompletedPart{ETag: out.ETag, PartNumber: aws.Int32(n)})
			size += int64(k)
		}
		if last {
			break
		}
	}
	if _, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: id,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: done}}); err != nil {
		return 0, fmt.Errorf("object store: complete %s: %w", key, err)
	}
	return size, nil
}

// Name returns the bucket's name.
func (s *S3) Name() string { return s.bucket }
