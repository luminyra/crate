package rpc

import (
	"context"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/crate/internal/application/files"
)

// Files implements FileService.
type Files struct {
	cratev1.UnimplementedFileServiceServer
	Service *files.Service
	Auth    *Auth
}

// CreateUpload allows the caller to upload a file.
func (s *Files) CreateUpload(ctx context.Context, r *cratev1.CreateUploadRequest) (*cratev1.CreateUploadResponse, error) {
	c, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return createUpload(ctx, s.Service, files.CreateUpload{
		Caller: c, Purpose: r.GetPurpose(), Name: r.GetName(), ContentType: r.GetContentType(), Size: r.GetSize(), SHA256: r.GetSha256(),
	})
}

// GetPartAddresses returns new addresses of parts.
func (s *Files) GetPartAddresses(ctx context.Context, r *cratev1.GetPartAddressesRequest) (*cratev1.GetPartAddressesResponse, error) {
	return call(ctx, s.Auth.Caller, s.Service, r, partAddresses)
}

// CompleteUpload makes an uploaded file available.
func (s *Files) CompleteUpload(ctx context.Context, r *cratev1.CompleteUploadRequest) (*cratev1.File, error) {
	return call(ctx, s.Auth.Caller, s.Service, r, completeUpload)
}

// GetDownloadURLs returns where files are.
func (s *Files) GetDownloadURLs(ctx context.Context, r *cratev1.GetDownloadURLsRequest) (*cratev1.GetDownloadURLsResponse, error) {
	return call(ctx, s.Auth.Caller, s.Service, r, downloadURLs)
}

// ListFiles lists the caller's files.
func (s *Files) ListFiles(ctx context.Context, r *cratev1.ListFilesRequest) (*cratev1.ListFilesResponse, error) {
	c, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return listFiles(ctx, s.Service, files.ListFiles{App: c.App, Uploader: c.ID, Purpose: r.GetPurpose(), Size: int(r.GetPageSize())}, r.GetPageToken())
}

// DeleteFile deletes a file of the caller's.
func (s *Files) DeleteFile(ctx context.Context, r *cratev1.DeleteFileRequest) (*cratev1.DeleteFileResponse, error) {
	return call(ctx, s.Auth.Caller, s.Service, r, deleteFile)
}

// Backend implements BackendService.
type Backend struct {
	cratev1.UnimplementedBackendServiceServer
	Service *files.Service
	Auth    *Auth
}

// CreateUpload allows an upload on behalf of a user or machine, or for the app.
func (s *Backend) CreateUpload(ctx context.Context, r *cratev1.BackendServiceCreateUploadRequest) (*cratev1.CreateUploadResponse, error) {
	c, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	return createUpload(ctx, s.Service, files.CreateUpload{
		Caller: c, Uploader: r.GetUploader(), Purpose: r.GetPurpose(), Name: r.GetName(), ContentType: r.GetContentType(), Size: r.GetSize(), SHA256: r.GetSha256(),
	})
}

// GetPartAddresses returns new addresses of parts.
func (s *Backend) GetPartAddresses(ctx context.Context, r *cratev1.GetPartAddressesRequest) (*cratev1.GetPartAddressesResponse, error) {
	return call(ctx, s.Auth.Backend, s.Service, r, partAddresses)
}

// CompleteUpload makes an uploaded file available.
func (s *Backend) CompleteUpload(ctx context.Context, r *cratev1.CompleteUploadRequest) (*cratev1.File, error) {
	return call(ctx, s.Auth.Backend, s.Service, r, completeUpload)
}

// GetFile returns a file, pending or completed.
func (s *Backend) GetFile(ctx context.Context, r *cratev1.GetFileRequest) (*cratev1.File, error) {
	c, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	f, err := s.Service.File(ctx, c, r.GetKey())
	if err != nil {
		return nil, err
	}
	return fileOf(f), nil
}

// ListFiles lists files of the app.
func (s *Backend) ListFiles(ctx context.Context, r *cratev1.BackendServiceListFilesRequest) (*cratev1.ListFilesResponse, error) {
	c, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	return listFiles(ctx, s.Service, files.ListFiles{App: c.App, Uploader: r.GetUploader(), Purpose: r.GetPurpose(), Size: int(r.GetPageSize())}, r.GetPageToken())
}

// GetDownloadURLs returns where files are.
func (s *Backend) GetDownloadURLs(ctx context.Context, r *cratev1.GetDownloadURLsRequest) (*cratev1.GetDownloadURLsResponse, error) {
	return call(ctx, s.Auth.Backend, s.Service, r, downloadURLs)
}

// DeleteFile deletes a file of the app.
func (s *Backend) DeleteFile(ctx context.Context, r *cratev1.DeleteFileRequest) (*cratev1.DeleteFileResponse, error) {
	return call(ctx, s.Auth.Backend, s.Service, r, deleteFile)
}

// GetUsage returns how much files hold.
func (s *Backend) GetUsage(ctx context.Context, r *cratev1.GetUsageRequest) (*cratev1.Usage, error) {
	c, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.Service.Usage(ctx, c.App, r.GetUploader())
	if err != nil {
		return nil, err
	}
	return &cratev1.Usage{Files: u.Files, Bytes: u.Bytes}, nil
}

// call runs a method that both services have for the caller that who finds.
func call[In, Out any](ctx context.Context, who func(context.Context) (files.Caller, error), s *files.Service, in In,
	method func(context.Context, *files.Service, files.Caller, In) (Out, error),
) (Out, error) {
	c, err := who(ctx)
	if err != nil {
		var zero Out
		return zero, err
	}
	return method(ctx, s, c, in)
}

func createUpload(ctx context.Context, s *files.Service, c files.CreateUpload) (*cratev1.CreateUploadResponse, error) {
	up, err := s.CreateUpload(ctx, c)
	if err != nil {
		return nil, err
	}
	count, size := up.File.Parts()
	return &cratev1.CreateUploadResponse{File: fileOf(up.File), PartCount: int32(count), PartSize: size, Parts: partsOf(up.Parts)}, nil //nolint:gosec // At most file.MaxParts.
}

func partAddresses(ctx context.Context, s *files.Service, c files.Caller, r *cratev1.GetPartAddressesRequest) (*cratev1.GetPartAddressesResponse, error) {
	numbers := make([]int, len(r.GetNumbers()))
	for i, n := range r.GetNumbers() {
		numbers[i] = int(n)
	}
	parts, err := s.PartAddresses(ctx, c, r.GetKey(), numbers)
	if err != nil {
		return nil, err
	}
	return &cratev1.GetPartAddressesResponse{Parts: partsOf(parts)}, nil
}

func completeUpload(ctx context.Context, s *files.Service, c files.Caller, r *cratev1.CompleteUploadRequest) (*cratev1.File, error) {
	f, err := s.CompleteUpload(ctx, c, r.GetKey())
	if err != nil {
		return nil, err
	}
	return fileOf(f), nil
}

func downloadURLs(ctx context.Context, s *files.Service, c files.Caller, r *cratev1.GetDownloadURLsRequest) (*cratev1.GetDownloadURLsResponse, error) {
	found, err := s.Downloads(ctx, c, r.GetKeys(), r.GetVariants())
	if err != nil {
		return nil, err
	}
	out := &cratev1.GetDownloadURLsResponse{}
	for _, d := range found {
		if d.Unavailable {
			out.UnavailableKeys = append(out.UnavailableKeys, d.File.Key)
			continue
		}
		out.Downloads = append(out.Downloads, &cratev1.Download{File: fileOf(d.File), Url: d.URL, ExpireTime: timestamp(d.ExpiresAt), VariantUrls: d.Variants})
	}
	return out, nil
}

func listFiles(ctx context.Context, s *files.Service, q files.ListFiles, token string) (*cratev1.ListFilesResponse, error) {
	var err error
	if q.After, err = cursorOf(token); err != nil {
		return nil, err
	}
	page, err := s.ListFiles(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &cratev1.ListFilesResponse{NextPageToken: pageToken(page.Next)}
	for _, f := range page.Files {
		out.Files = append(out.Files, fileOf(f))
	}
	return out, nil
}

func deleteFile(ctx context.Context, s *files.Service, c files.Caller, r *cratev1.DeleteFileRequest) (*cratev1.DeleteFileResponse, error) {
	if err := s.DeleteFile(ctx, c, r.GetKey()); err != nil {
		return nil, err
	}
	return &cratev1.DeleteFileResponse{}, nil
}
