package service

import (
	"net/http"
	"strings"
	"testing"
)

func TestRawFileErrorClassification(t *testing.T) {
	missingRef := &RawFileError{Repo: "acme/app", Path: "preview/docker-compose.yml",
		Ref: "deadbeef", Status: http.StatusNotFound,
		Body: `{"message":"No commit found for the ref deadbeef"}`}
	if !IsMissingRef(missingRef) {
		t.Fatal("a 'No commit found' 404 must be classified as a missing ref")
	}
	if !strings.Contains(missingRef.Error(), "ref 不存在") {
		t.Fatalf("message should name the missing ref: %s", missingRef.Error())
	}
	if strings.Contains(missingRef.Error(), "@") {
		t.Fatalf("the reason must not repeat repo@ref, the caller adds it: %s", missingRef.Error())
	}

	missingFile := &RawFileError{Repo: "acme/app", Path: "preview/docker-compose.yml",
		Ref: "feat/x", Status: http.StatusNotFound, Body: `{"message":"Not Found"}`}
	if IsMissingRef(missingFile) {
		t.Fatal("a plain 404 is a missing file, not a missing ref")
	}
	if !strings.Contains(missingFile.Error(), "该 ref 上没有这个文件") {
		t.Fatalf("message should tell the file is missing: %s", missingFile.Error())
	}

	serverError := &RawFileError{Status: http.StatusInternalServerError, Body: "boom"}
	if IsMissingRef(serverError) {
		t.Fatal("5xx must not be treated as a missing ref")
	}
}
