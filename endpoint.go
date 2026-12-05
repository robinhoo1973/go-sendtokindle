package sendtokindle

import (
	"fmt"
	"time"
)

// Endpoint identifies a generation of Amazon's Send to Kindle delivery protocol.
//
// The two generations share authentication, request signing and the response
// shapes, but differ in host, paths and JSON payload spelling. The zero value is
// EndpointLegacy, which keeps existing callers on the established flow.
type Endpoint string

const (
	// EndpointLegacy is the original Send to Kindle service used by the desktop
	// application: stkservice.amazon.com with PascalCase top-level payload keys
	// (ClientInfo, DocumentMetadata), deliveryMechanism "WIFI" and outputFormat
	// "MOBI". It remains the default.
	EndpointLegacy Endpoint = "legacy"

	// EndpointKindleDocs is the newer Kindle Docs flow: kd.amazon.com with
	// camelCase top-level payload keys (clientInfo, documentMetadata), explicit
	// fileSize/forceConvert/sendTimeMillis fields and shouldExtractWebContent.
	//
	// EXPERIMENTAL: the request shapes in this package follow the public
	// stkclient v0.3.0 reference, but this project has not verified the flow
	// against a live Amazon account. Amazon can change or remove it without
	// notice. Prefer EndpointLegacy until that verification happens.
	EndpointKindleDocs Endpoint = "kindle-docs"
)

// endpointAdapter builds one wire request per delivery operation. It is internal
// so the public API stays a small, stable set of Endpoint values.
type endpointAdapter interface {
	generation() Endpoint
	devices() apiRequest
	uploadURL(size int64) apiRequest
	send(doc Document, targets []string, stkToken string) apiRequest
}

// apiRequest is an unsigned request: the host and path identify the target, the
// body carries operation-specific fields, and clientInfoKey names the wrapper
// added by call. path is the URL request target and includes any query string,
// which the signature covers.
type apiRequest struct {
	host          string
	path          string
	body          map[string]any
	clientInfoKey string
}

func adapterFor(e Endpoint) (endpointAdapter, error) {
	switch e {
	case "", EndpointLegacy:
		return legacyAdapter{}, nil
	case EndpointKindleDocs:
		return kindleDocsAdapter{}, nil
	default:
		return nil, fmt.Errorf("stk: unknown endpoint %q", e)
	}
}

// documentMetadata is the shared document descriptor. The two endpoints differ
// in the spelling of the wrapping key (DocumentMetadata vs documentMetadata).
func documentMetadata(doc Document) map[string]any {
	return map[string]any{
		"author":      doc.Author,
		"crc32":       0,
		"inputFormat": doc.Format,
		"title":       doc.Title,
	}
}

// ---------------------------------------------------------------- legacy

type legacyAdapter struct{}

func (legacyAdapter) generation() Endpoint { return EndpointLegacy }

func (legacyAdapter) request(path string, body map[string]any) apiRequest {
	return apiRequest{
		host: legacyHost, path: path, body: body, clientInfoKey: "ClientInfo",
	}
}

func (a legacyAdapter) devices() apiRequest {
	return a.request("/GetListOfOwnedDevices", map[string]any{})
}

func (a legacyAdapter) uploadURL(size int64) apiRequest {
	return a.request("/GetUploadUrl", map[string]any{"fileSize": size})
}

func (a legacyAdapter) send(doc Document, targets []string, stkToken string) apiRequest {
	return a.request("/SendToKindle", map[string]any{
		"DocumentMetadata":  documentMetadata(doc),
		"archive":           !doc.NoArchive,
		"deliveryMechanism": "WIFI",
		"outputFormat":      "MOBI",
		"stkToken":          stkToken,
		"targetDevices":     targets,
	})
}

// ---------------------------------------------------------------- Kindle Docs

// Kindle Docs request shapes follow the public stkclient v0.3.0 reference (MIT, © 2022
// Max Johnson). This project has not live-verified them against Amazon.
type kindleDocsAdapter struct{}

func (kindleDocsAdapter) generation() Endpoint { return EndpointKindleDocs }

func (kindleDocsAdapter) request(path string, body map[string]any) apiRequest {
	return apiRequest{
		host: kindleDocsHost, path: path, body: body, clientInfoKey: "clientInfo",
	}
}

func (a kindleDocsAdapter) devices() apiRequest {
	return a.request("/import/kindle-doc/get-device-list", map[string]any{})
}

func (a kindleDocsAdapter) uploadURL(size int64) apiRequest {
	return a.request("/import/upload-url", map[string]any{"fileSize": size})
}

func (a kindleDocsAdapter) send(doc Document, targets []string, stkToken string) apiRequest {
	return a.request("/import/kindle-doc/send-to-kindle", map[string]any{
		"documentMetadata":        documentMetadata(doc),
		"archive":                 !doc.NoArchive,
		"fileSize":                doc.Size,
		"forceConvert":            doc.ForceConvert,
		"sendTimeMillis":          time.Now().UnixMilli(),
		"shouldExtractWebContent": false,
		"stkToken":                stkToken,
		"targetDevices":           targets,
	})
}
