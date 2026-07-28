package storage

import (
	"context"
	"fmt"
	"time"

	awsconf "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/school-erp/backend/internal/config"
)

// Store speaks the S3 API only — never an R2- or AWS-specific SDK. Moving from
// Cloudflare R2 (Stage D) to S3 Mumbai (Stage S) is two environment variables.
type Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	ttl     time.Duration
}

func New(ctx context.Context, cfg config.Storage) (*Store, error) {
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("S3_BUCKET is required")
	}

	opts := []func(*awsconf.LoadOptions) error{awsconf.WithRegion(cfg.Region)}
	if cfg.AccessKey != "" {
		opts = append(opts, awsconf.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
		))
	}

	awsCfg, err := awsconf.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = &cfg.Endpoint
		}
		o.UsePathStyle = cfg.UsePathStyle
	})

	return &Store{
		client:  client,
		presign: s3.NewPresignClient(client),
		bucket:  cfg.Bucket,
		ttl:     cfg.PresignTTL,
	}, nil
}

// PresignPut lets the client upload straight to object storage. Bytes never pass
// through the API, which matters when a school bulk-uploads 5,000 student photos.
func (s *Store) PresignPut(ctx context.Context, key, contentType string) (string, error) {
	req, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      &s.bucket,
		Key:         &key,
		ContentType: &contentType,
	}, s3.WithPresignExpires(s.ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// PresignGet issues a short-lived read URL. Private documents (TCs, medical
// records) are never public-read; the object ACL stays private and access is
// always brokered here so RBAC applies.
func (s *Store) PresignGet(ctx context.Context, key string) (string, error) {
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
	}, s3.WithPresignExpires(s.ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	return err
}

// Key builds a tenant-scoped object key. Keeping the tenant slug as the first
// path segment makes per-school export, lifecycle rules and deletion trivial.
func Key(tenantSlug, category, filename string) string {
	return fmt.Sprintf("%s/%s/%s", tenantSlug, category, filename)
}
