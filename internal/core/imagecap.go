package core

import "errata-agent/internal/files"

const ModelImageEdge = files.ModelEdge

const ModelImageQuality = files.ModelQuality

func modelCopy(raw []byte, contentType string) ([]byte, string) {
	return files.ModelCopy(raw, contentType)
}
