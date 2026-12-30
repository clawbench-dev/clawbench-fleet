package httpapi

import (
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/fleet"
	"clawbench-fleet/internal/store"
)

const maxMarketUploadBody = 60 << 20

// maxMarketUploadBatchBody caps one batch upload (several packages in one
// request). Ten packages at the per-package 50MB limit would be 500MB; 200MB
// keeps the request bounded while still allowing a normal batch.
const maxMarketUploadBatchBody = 200 << 20

func (s *Server) handleMarketList(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.MarketList(r.URL.Query().Get("kind"))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldItems: items})
}

func (s *Server) handleMarketItem(w http.ResponseWriter, r *http.Request) {
	item, err := s.svc.MarketItemDetail(r.URL.Query().Get("kind"), r.URL.Query().Get("id"))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldItem: item})
}

func (s *Server) handleMarketUpload(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	r.Body = http.MaxBytesReader(w, r.Body, maxMarketUploadBody)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_upload", "读取上传文件失败："+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "missing_file", "请选择要上传的压缩包")
		return
	}
	defer func() { _ = file.Close() }()
	version := r.FormValue("version")
	if version == "" {
		version = r.URL.Query().Get("version")
	}
	item, err := s.svc.UploadMarketPackage(kind, file, header.Filename, version)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "market.upload", nil, map[string]any{
		fieldKind: kind, fieldID: item.ID, fieldVersion: item.Version,
	}, nil)
	writeJSON(w, http.StatusCreated, map[string]any{fieldItem: item})
}

// handleMarketUploadBatch uploads several zip packages of one kind in one
// request. Each file is validated independently: a bad package is reported in
// the errors list and the rest still go through.
func (s *Server) handleMarketUploadBatch(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	r.Body = http.MaxBytesReader(w, r.Body, maxMarketUploadBatchBody)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_upload", "读取上传文件失败："+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeErr(w, http.StatusBadRequest, "missing_file", "请选择要上传的压缩包")
		return
	}
	version := r.FormValue("version")
	if version == "" {
		version = r.URL.Query().Get("version")
	}
	type uploadError struct {
		Filename string `json:"filename"`
		Error    string `json:"error"`
	}
	items := make([]domain.MarketItem, 0, len(files))
	errs := make([]uploadError, 0)
	for _, header := range files {
		file, err := header.Open()
		if err != nil {
			errs = append(errs, uploadError{Filename: header.Filename, Error: "读取文件失败：" + err.Error()})
			continue
		}
		item, uploadErr := s.svc.UploadMarketPackage(kind, file, header.Filename, version)
		_ = file.Close()
		if uploadErr != nil {
			errs = append(errs, uploadError{Filename: header.Filename, Error: uploadErr.Error()})
			continue
		}
		items = append(items, *item)
		s.svc.Audit(auditCtx(r), "market.upload", nil, map[string]any{
			fieldKind: kind, fieldID: item.ID, fieldVersion: item.Version,
		}, nil)
	}
	writeJSON(w, http.StatusCreated, map[string]any{fieldItems: items, "errors": errs})
}

func (s *Server) handleMarketMCP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_body", "读取请求内容失败")
		return
	}
	item, err := s.svc.SaveMarketMCP(body)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "market.upload", nil, map[string]any{
		fieldKind: domain.MarketKindMCP, fieldID: item.ID, fieldVersion: item.Version,
	}, nil)
	writeJSON(w, http.StatusCreated, map[string]any{fieldItem: item})
}

func (s *Server) handleMarketDelete(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	id := r.URL.Query().Get("id")
	if err := s.svc.DeleteMarketItem(kind, id); err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "market.delete", nil, map[string]any{fieldKind: kind, fieldID: id}, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMarketDownload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	dl, err := s.svc.GetMarketDownload(q.Get("kind"), q.Get("id"), q.Get("version"))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.RecordMarketDownload(q.Get("kind"), q.Get("id"))
	s.svc.Audit(auditCtx(r), "market.download", nil, map[string]any{
		fieldKind: q.Get("kind"), fieldID: q.Get("id"), fieldVersion: q.Get("version"),
	}, nil)
	if dl.Data != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", attachmentDisposition(dl.Filename))
		w.WriteHeader(http.StatusOK)
		//nolint:gosec // JSON attachment built from the stored server.json definition.
		_, _ = w.Write(dl.Data)
		return
	}
	serveMarketFile(w, r, dl.Path, dl.Filename)
}

func (s *Server) handleMarketInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"base_url":     s.svc.MarketBaseURL(),
		"sources":      s.svc.MarketSourceURLs(),
		"source_types": fleet.MarketSourceTypes(),
		"source_id":    fleet.MarketSourceID,
		"source_name":  fleet.MarketSourceName,
	})
}

// --- public tenant-facing endpoints (no admin session) ---

// marketPublic guards the read-only market routes. With a configured token the
// caller must send it as a bearer token; without one, only same-host
// (loopback) requests are accepted so the default 0.0.0.0 admin listener does
// not expose the hosted catalog to the whole network.
func (s *Server) marketPublic(next http.HandlerFunc) http.HandlerFunc {
	token := strings.TrimSpace(s.cfg.Market.Token)
	return func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			got := r.Header.Get("Authorization")
			want := "Bearer " + token
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				writeErr(w, http.StatusUnauthorized, "unauthorized", "需要企业市场访问令牌")
				return
			}
		} else if !isLoopbackRemote(r.RemoteAddr) {
			writeErr(w, http.StatusForbidden, "forbidden", "企业市场只允许本机实例访问")
			return
		}
		next(w, r)
	}
}

func isLoopbackRemote(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (s *Server) handlePublicAppsIndex(w http.ResponseWriter, r *http.Request) {
	idx, err := s.svc.AppsIndex(s.svc.MarketBaseURL())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "market_error", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, idx)
}

func (s *Server) handlePublicSkillsIndex(w http.ResponseWriter, r *http.Request) {
	idx, err := s.svc.SkillsIndex(s.svc.MarketBaseURL())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "market_error", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, idx)
}

func (s *Server) handlePublicWorkflowsIndex(w http.ResponseWriter, r *http.Request) {
	idx, err := s.svc.WorkflowsIndex(s.svc.MarketBaseURL())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "market_error", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, idx)
}

func (s *Server) handlePublicPackage(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path, err := s.svc.GetMarketPackage(kind, r.PathValue("id"), r.PathValue("version"))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeErr(w, http.StatusNotFound, "not_found", "安装包不存在")
				return
			}
			writeServiceErr(w, err)
			return
		}
		s.svc.RecordMarketDownload(kind, r.PathValue("id"))
		filename := r.PathValue("id") + "-" + r.PathValue("version") + ".zip"
		serveMarketFile(w, r, path, filename)
	}
}

func (s *Server) handlePublicMCPServers(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	res, err := s.svc.MCPServers(r.URL.Query().Get("search"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "market_error", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePublicMCPServerDetail(w http.ResponseWriter, r *http.Request) {
	res, err := s.svc.MCPServerDetail(r.PathValue("name"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "MCP 服务不存在")
			return
		}
		writeServiceErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

func serveMarketFile(w http.ResponseWriter, r *http.Request, path, filename string) {
	//nolint:gosec // path is resolved and checked under the market directory by the service.
	if _, err := os.Stat(path); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "文件不存在")
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(path))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", attachmentDisposition(filename))
	//nolint:gosec // see above: the service validated the path before returning it.
	http.ServeFile(w, r, path)
}

func attachmentDisposition(filename string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); v != "" {
		return v
	}
	return `attachment; filename="download"`
}
