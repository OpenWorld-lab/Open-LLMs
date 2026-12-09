// Package fetch baixa arquivos com retomada e barra de progresso,
// e extrai os pacotes do llama.cpp.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Progress recebe (baixado, total) em bytes; total pode ser 0 se desconhecido.
type Progress func(done, total int64)

// Download baixa url para dest. Usa dest+".part" e continua de onde parou.
func Download(url, dest string, prog Progress) error {
	return DownloadCtx(context.Background(), url, dest, prog)
}

// DownloadCtx e o Download que para quando ctx e cancelado; o .part fica,
// e o proximo download continua dali.
func DownloadCtx(ctx context.Context, url, dest string, prog Progress) error {
	part := dest + ".part"
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(attempt*2) * time.Second):
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = try(ctx, url, part, prog)
		if lastErr == nil {
			return os.Rename(part, dest)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("nao consegui baixar %s: %w", url, lastErr)
}

func try(ctx context.Context, url, part string, prog Progress) error {
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "open-llms")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		have = 0
		flags |= os.O_TRUNC
	case http.StatusRequestedRangeNotSatisfiable:
		return nil // ja estava completo
	default:
		return fmt.Errorf("servidor respondeu %s", resp.Status)
	}
	total := int64(0)
	if resp.ContentLength > 0 {
		total = have + resp.ContentLength
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	done := have
	last := time.Time{}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			if prog != nil && time.Since(last) > 200*time.Millisecond {
				prog(done, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if prog != nil {
		prog(done, total)
	}
	if total > 0 && done < total {
		return fmt.Errorf("download incompleto")
	}
	return nil
}

// ExtractBinaries abre o pacote (zip ou tar.gz) e copia para destDir todos os
// arquivos da pasta que contem o arquivo marker (ex.: llama-server).
func ExtractBinaries(archive, destDir, marker string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	if strings.HasSuffix(archive, ".zip") {
		return extractZip(archive, destDir, marker)
	}
	return extractTarGz(archive, destDir, marker)
}

func dirOf(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[:i]
	}
	return ""
}

func baseOf(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	return name[strings.LastIndex(name, "/")+1:]
}

func extractZip(archive, destDir, marker string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	want := "\x00"
	for _, f := range z.File {
		if baseOf(f.Name) == marker {
			want = dirOf(f.Name)
		}
	}
	if want == "\x00" {
		return fmt.Errorf("%s nao encontrado no pacote", marker)
	}
	for _, f := range z.File {
		if f.FileInfo().IsDir() || dirOf(f.Name) != want {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(filepath.Join(destDir, baseOf(f.Name)), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(archive, destDir, marker string) error {
	// duas passadas: acha a pasta do marker, depois copia
	want := "\x00"
	if err := walkTar(archive, func(h *tar.Header, r io.Reader) error {
		if baseOf(h.Name) == marker && h.Typeflag == tar.TypeReg {
			want = dirOf(h.Name)
		}
		return nil
	}); err != nil {
		return err
	}
	if want == "\x00" {
		return fmt.Errorf("%s nao encontrado no pacote", marker)
	}
	return walkTar(archive, func(h *tar.Header, r io.Reader) error {
		if dirOf(h.Name) != want {
			return nil
		}
		dst := filepath.Join(destDir, baseOf(h.Name))
		switch h.Typeflag {
		case tar.TypeSymlink:
			os.Remove(dst)
			return os.Symlink(h.Linkname, dst)
		case tar.TypeReg:
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)|0o644)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, r)
			out.Close()
			return err
		}
		return nil
	})
}

func walkTar(archive string, fn func(*tar.Header, io.Reader) error) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(h, tr); err != nil {
			return err
		}
	}
}
