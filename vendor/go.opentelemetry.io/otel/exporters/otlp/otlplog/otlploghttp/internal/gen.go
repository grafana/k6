// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package internal provides internal functionality for the otlploghttp
// package.
package internal

//go:generate gotmpl --body=../../../../../internal/shared/otlp/response.go.tmpl "--data={}" --out=response.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/response_test.go.tmpl "--data={}" --out=response_test.go

//go:generate  gotmpl --body=../../../../../internal/shared/x/x.go.tmpl "--data={ \"pkg\": \"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp\" }"  --out=x/x.go
//go:generate gotmpl --body=../../../../../internal/shared/x/x_test.go.tmpl "--data={}" --out=x/x_test.go

//go:generate gotmpl --body=../../../../../internal/shared/otlp/retry/retry.go.tmpl "--data={}" --out=retry/retry.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/retry/retry_test.go.tmpl "--data={}" --out=retry/retry_test.go

//go:generate gotmpl --body=../../../../../internal/shared/otlp/otlplog/transform/attr_test.go.tmpl "--data={ \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/attr_test.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/otlplog/transform/log.go.tmpl "--data={ \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/log.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/otlplog/transform/log_attr_test.go.tmpl "--data={ \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/log_attr_test.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/otlplog/transform/log_test.go.tmpl "--data={ \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/log_test.go

//go:generate gotmpl --body=../../../../../internal/shared/otlp/transform/utf8.go.tmpl "--data={ \"pkg\": \"transform\", \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/utf8.go
//go:generate gotmpl --body=../../../../../internal/shared/otlp/transform/utf8_test.go.tmpl "--data={ \"pkg\": \"transform\", \"protoImportPath\": \"go.opentelemetry.io/proto/slim/otlp\" }" --out=transform/utf8_test.go
