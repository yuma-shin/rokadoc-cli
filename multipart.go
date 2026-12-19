package main

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
)

const maxInputSize = 16 * 1024 * 1024

func openInput(path string) (*os.File, int64, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, errors.New("input file must exist and be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, errors.New("could not open input file")
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, 0, errors.New("input file must be a regular file")
	}
	return file, info.Size(), nil
}

func readInput(path string) ([]byte, error) {
	file, _, err := openInput(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxInputSize+1))
	if err != nil {
		return nil, errors.New("could not read input file")
	}
	if len(data) > maxInputSize {
		return nil, errors.New("query and JSON input files are limited to 16 MiB")
	}
	return data, nil
}

type multipartBody struct {
	reader      io.Reader
	contentType string
	length      int64
	files       []*os.File
}

func (b *multipartBody) close() {
	for _, file := range b.files {
		file.Close()
	}
}

func newMultipart(fields, texts, uploads parameters) (_ *multipartBody, err error) {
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
	for _, field := range fields {
		if err := writer.WriteField(field.name, field.value); err != nil {
			return nil, errors.New("could not encode text field")
		}
	}
	for _, group := range []struct {
		fields parameters
		upload bool
	}{{texts, false}, {uploads, true}} {
		for _, input := range group.fields {
			file, size, err := openInput(input.value)
			if err != nil {
				return nil, err
			}
			body.files = append(body.files, file)
			if group.upload {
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
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("could not finish multipart body")
	}
	flush()
	body.reader = io.MultiReader(parts...)
	return body, nil
}
