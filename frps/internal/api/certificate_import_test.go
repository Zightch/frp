package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestCertificateAssetsPasteRejectsInvalidContent(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	response := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "bad-cert",
			"crt":  "not a pem",
			"key":  "not a key",
		},
		http.StatusUnprocessableEntity,
		sessionCookie,
	)
	if response.JSON["error_code"] != "certificate_asset_validation_failed" {
		t.Fatalf("unexpected error code: %#v", response.JSON)
	}

	details := response.JSON["details"].(map[string]any)
	issues := details["issues"].([]any)
	if len(issues) == 0 {
		t.Fatalf("expected structured issues: %#v", response.JSON)
	}
	firstIssue := issues[0].(map[string]any)
	if firstIssue["field"] != "crt" {
		t.Fatalf("unexpected first issue: %#v", firstIssue)
	}
}

func TestCertificateAssetsPasteAutoDetectsTypeAndIssuer(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	now := time.Now().UTC()

	root := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "imported-root",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
	})
	rootResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "imported-root",
			"crt":  root.CertPEM,
			"key":  root.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	rootItem := rootResponse.JSON["item"].(map[string]any)
	if rootItem["asset_type"] != "ca" {
		t.Fatalf("expected root import to be detected as ca: %#v", rootItem)
	}

	leaf := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "leaf.example.com",
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &root,
	})
	leafResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "leaf-cert",
			"crt":  leaf.CertPEM,
			"key":  leaf.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	leafItem := leafResponse.JSON["item"].(map[string]any)
	if leafItem["asset_type"] != "certificate" {
		t.Fatalf("expected leaf import to be detected as certificate: %#v", leafItem)
	}
	if _, exists := leafItem["issuer_asset_id"]; exists {
		t.Fatalf("expected uploaded leaf to omit issuer_asset_id: %#v", leafItem)
	}

	intermediate := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "intermediate-ca",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &root,
	})
	intermediateResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "intermediate-ca",
			"crt":  intermediate.CertPEM,
			"key":  intermediate.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	intermediateItem := intermediateResponse.JSON["item"].(map[string]any)
	if intermediateItem["asset_type"] != "ca" {
		t.Fatalf("expected intermediate import to be detected as ca: %#v", intermediateItem)
	}
	if _, exists := intermediateItem["issuer_asset_id"]; exists {
		t.Fatalf("expected uploaded intermediate to omit issuer_asset_id: %#v", intermediateItem)
	}
}

func TestCertificateAssetsUploadRejectsDuplicateContent(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	ca := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "uploaded-root",
		IsCA:       true,
		NotBefore:  time.Now().UTC().Add(-time.Hour),
		NotAfter:   time.Now().UTC().Add(24 * time.Hour),
	})

	created := performMultipartRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/upload",
		map[string]string{
			"name": "uploaded-root-a",
		},
		map[string]string{
			"crt": ca.CertPEM,
			"key": ca.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	createdItem := created.JSON["item"].(map[string]any)
	if createdItem["asset_type"] != "ca" {
		t.Fatalf("expected upload import to be detected as ca: %#v", createdItem)
	}

	duplicate := performMultipartRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/upload",
		map[string]string{
			"name": "uploaded-root-b",
		},
		map[string]string{
			"crt": ca.CertPEM,
			"key": ca.KeyPEM,
		},
		http.StatusConflict,
		sessionCookie,
	)
	if duplicate.JSON["error_code"] != "certificate_asset_duplicate_content" {
		t.Fatalf("unexpected duplicate response: %#v", duplicate.JSON)
	}
	details := duplicate.JSON["details"].(map[string]any)
	duplicates := details["duplicates"].([]any)
	if len(duplicates) != 1 {
		t.Fatalf("unexpected duplicate details: %#v", duplicate.JSON)
	}
}

func TestCertificateAssetsDeleteCascadeIncludesUploadedDependencyChain(t *testing.T) {
	store := newTestStore(t)

	server, sessionCookie := newManagementTestServer(t, store, Options{})
	now := time.Now().UTC()

	root := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "delete-upload-root",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
	})
	rootResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "delete-upload-root",
			"crt":  root.CertPEM,
			"key":  root.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	rootID := int64(rootResponse.JSON["item"].(map[string]any)["id"].(float64))

	intermediate := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "delete-upload-intermediate",
		IsCA:       true,
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &root,
	})
	intermediateResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "delete-upload-intermediate",
			"crt":  intermediate.CertPEM,
			"key":  intermediate.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	intermediateID := int64(intermediateResponse.JSON["item"].(map[string]any)["id"].(float64))

	leaf := issueAPITestCertificate(t, apiTestCertificateSpec{
		CommonName: "delete-upload-leaf",
		NotBefore:  now.Add(-time.Hour),
		NotAfter:   now.Add(24 * time.Hour),
		Issuer:     &intermediate,
	})
	leafResponse := performRequest(
		t,
		server.Handler(),
		http.MethodPost,
		"/api/v1/certificate-assets/paste",
		map[string]any{
			"name": "delete-upload-leaf",
			"crt":  leaf.CertPEM,
			"key":  leaf.KeyPEM,
		},
		http.StatusCreated,
		sessionCookie,
	)
	leafID := int64(leafResponse.JSON["item"].(map[string]any)["id"].(float64))

	impact := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10)+"/delete-impact",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if impact.JSON["requires_confirmation"] != true {
		t.Fatalf("expected delete impact confirmation: %#v", impact.JSON)
	}

	affectedItems := impact.JSON["affected_items"].([]any)
	if len(affectedItems) != 2 {
		t.Fatalf("unexpected affected items: %#v", impact.JSON)
	}

	affectedIDs := make(map[int64]struct{}, len(affectedItems))
	for _, raw := range affectedItems {
		item := raw.(map[string]any)
		asset := item["item"].(map[string]any)
		affectedIDs[int64(asset["id"].(float64))] = struct{}{}
	}
	if _, exists := affectedIDs[intermediateID]; !exists {
		t.Fatalf("expected intermediate in delete impact: %#v", impact.JSON)
	}
	if _, exists := affectedIDs[leafID]; !exists {
		t.Fatalf("expected leaf in delete impact: %#v", impact.JSON)
	}

	deleteBlocked := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10),
		nil,
		http.StatusConflict,
		sessionCookie,
	)
	if deleteBlocked.JSON["error_code"] != "certificate_asset_delete_requires_confirmation" {
		t.Fatalf("unexpected delete blocked payload: %#v", deleteBlocked.JSON)
	}

	deleted := performRequest(
		t,
		server.Handler(),
		http.MethodDelete,
		"/api/v1/certificate-assets/"+strconv.FormatInt(rootID, 10)+"?cascade=true",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	deletedIDs := deleted.JSON["deleted_ids"].([]any)
	if len(deletedIDs) != 3 {
		t.Fatalf("expected root, intermediate and leaf to be deleted: %#v", deleted.JSON)
	}

	listAfterDelete := performRequest(
		t,
		server.Handler(),
		http.MethodGet,
		"/api/v1/certificate-assets",
		nil,
		http.StatusOK,
		sessionCookie,
	)
	if len(listAfterDelete.JSON["items"].([]any)) != 0 {
		t.Fatalf("expected empty asset list after delete: %#v", listAfterDelete.JSON)
	}
}

func performMultipartRequest(
	t *testing.T,
	handler http.Handler,
	method string,
	target string,
	fields map[string]string,
	files map[string]string,
	wantStatus int,
	cookies ...*http.Cookie,
) testResponse {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatalf("write multipart field: %v", err)
		}
	}
	for field, value := range files {
		part, err := writer.CreateFormFile(field, field+".pem")
		if err != nil {
			t.Fatalf("create multipart file: %v", err)
		}
		if _, err := io.Copy(part, bytes.NewBufferString(value)); err != nil {
			t.Fatalf("write multipart file: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	request := httptest.NewRequest(method, target, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != wantStatus {
		t.Fatalf("unexpected status for %s %s: got %d want %d body=%s", method, target, recorder.Code, wantStatus, recorder.Body.String())
	}

	response := testResponse{
		JSON:    map[string]any{},
		Cookies: recorder.Result().Cookies(),
	}
	if recorder.Body.Len() == 0 {
		return response
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response.JSON); err != nil {
		t.Fatalf("decode multipart response: %v", err)
	}
	return response
}
