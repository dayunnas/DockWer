package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
)

func osGetenv(k string) string { return strings.TrimSpace(os.Getenv(k)) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, data any, message string) {
	writeJSON(w, 200, map[string]any{"data": data, "message": message, "success": true})
}

func writeMsg(w http.ResponseWriter, message string) {
	writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": message, "success": true})
}

func writeFail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"data": nil, "message": message, "success": false})
}

func writeFailWithDetail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"success": false, "message": message, "detail": message})
}

func readJSON(r *http.Request, out any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func readBodyMap(r *http.Request) map[string]any {
	var m map[string]any
	_ = readJSON(r, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func queryBool(r *http.Request, key string, fallback bool) bool {
	v := r.URL.Query().Get(key)
	if v == "" {
		return fallback
	}
	switch strings.ToLower(v) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return fallback
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func httpErrorStatus(err error) int {
	var he *HTTPError
	if errors.As(err, &he) {
		if he.Status >= 400 && he.Status < 600 {
			return he.Status
		}
	}
	return 500
}

func writeErr(w http.ResponseWriter, err error) {
	status := httpErrorStatus(err)
	msg := err.Error()
	if he, ok := err.(*HTTPError); ok {
		msg = he.Message
	}
	writeFail(w, status, msg)
}
