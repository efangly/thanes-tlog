// Package s3store keeps firmware files in an S3 compatible bucket (RustFS). The bucket
// lets anyone download by URL; only this server writes to it.
package s3store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"foam/internal/domain"
	"foam/internal/port"
)

// timeout bounds one operation: request contexts here have no deadline of their own.
const timeout = 30 * time.Second

type Store struct {
	client *minio.Client
	bucket string
	base   string // public URL of the bucket
}

var _ port.FileStore = (*Store)(nil)

// New takes the endpoint as http(s)://host[:port].
func New(endpoint, accessKey, secretKey, bucket string) (*Store, error) {
	u, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" {
		return nil, errors.New("S3_ENDPOINT must be http(s)://host[:port] without a path")
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure:       u.Scheme == "https",
		Region:       "us-east-1",
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, err
	}
	return &Store{client: client, bucket: bucket, base: u.String() + "/" + bucket}, nil
}

// Put refuses a taken name: a box may be downloading the file that is there. The check
// comes first, If-None-Match covers two uploads of the same name at once.
func (s *Store) Put(ctx context.Context, name string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	taken := fmt.Errorf("%w: %s is already in storage", domain.ErrConflict, name)

	_, err := s.client.StatObject(ctx, s.bucket, name, minio.StatObjectOptions{})
	if err == nil {
		return taken
	}
	if minio.ToErrorResponse(err).Code != minio.NoSuchKey {
		return fmt.Errorf("%w: %v", domain.ErrStorage, err)
	}

	opts := minio.PutObjectOptions{ContentType: "application/octet-stream"}
	opts.SetMatchETagExcept("*")
	_, err = s.client.PutObject(ctx, s.bucket, name, bytes.NewReader(data), int64(len(data)), opts)
	if minio.ToErrorResponse(err).Code == minio.PreconditionFailed {
		return taken
	}
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrStorage, err)
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := s.client.RemoveObject(ctx, s.bucket, name, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("%w: %v", domain.ErrStorage, err)
	}
	return nil
}

func (s *Store) URL(name string) string { return s.base + "/" + url.PathEscape(name) }
