package main

import (
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/testsupport"
)

func daemonTestGenerationSanitizer() review.GenerationRequestSanitizer {
	return testsupport.NewCleanGenerationSanitizer()
}

func daemonTestVerificationSanitizer() review.VerificationRequestSanitizer {
	return testsupport.NewCleanVerificationSanitizer()
}
