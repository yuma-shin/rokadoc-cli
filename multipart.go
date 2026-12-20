package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
)

const maxInputSize = 16 * 1024 * 1024

func openInput(ctx context.Context, path string) (*os.File, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, fmt.Errorf("could not open input file: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, errors.New("input file must exist and be a regular file")
	}
	// #nosec G304 -- The user explicitly selects the file, and the opened handle is checked for regular-file type.
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, errors.New("could not open input file")
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, 0, errors.New("input file must be a regular file")
	}
	return file, info.Size(), nil
}

func readInput(ctx context.Context, path string, limit int) ([]byte, error) {
	file, size, err := openInput(ctx, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	tooLarge := error(queryTooLarge)
	if limit == maxInputSize {
		tooLarge = errors.New("query and JSON input files are limited to 16 MiB")
	}
	if size > int64(limit) {
		return nil, tooLarge
	}
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, int64(limit)+1))
	if err != nil {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("could not read input file: %w", err)
		}
		return nil, errors.New("could not read input file")
	}
	if len(data) > limit {
		return nil, tooLarge
	}
	return data, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type multipartBody struct {
	reader      io.Reader
	contentType string
	length      int64
	files       []*os.File
}

func (b *multipartBody) close() {
	for _, file := range b.files {
		_ = file.Close()
	}
}

func newMultipart(ctx context.Context, fields parameters) (_ *multipartBody, err error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	body := &multipartBody{contentType: writer.FormDataContentType()}
	defer func() {
		if err != nil {
			body.close()
		}
	}()
	var parts []io.Reader
	flush := func() {
		parts = append(parts, bytes.NewReader(bytes.Clone(buffer.Bytes())))
		body.length += int64(buffer.Len())
		buffer.Reset()
	}
	for _, input := range fields {
		if input.kind == literal {
			if err := writer.WriteField(input.name, input.value); err != nil {
				return nil, errors.New("could not encode text field")
			}
			continue
		}
		file, size, err := openInput(ctx, input.value)
		if err != nil {
			return nil, err
		}
		body.files = append(body.files, file)
		if input.kind == uploadFile {
			name := filepath.Base(input.value)
			if strings.IndexFunc(name, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
				return nil, errors.New("upload filename contains a control character")
			}
			_, err = writer.CreateFormFile(input.name, name)
		} else {
			_, err = writer.CreateFormField(input.name)
		}
		if err != nil {
			return nil, errors.New("could not encode multipart file header")
		}
		// The multipart writer emits the headers; file contents are read only as HTTP sends them.
		flush()
		parts = append(parts, io.LimitReader(file, size))
		body.length += size
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("could not finish multipart body")
	}
	flush()
	body.reader = contextReader{ctx, io.MultiReader(parts...)}
	return body, nil
}
