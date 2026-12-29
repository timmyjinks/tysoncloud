package util

const PreviewURLKey = "PREVIEW_URL"

func MergePreviewServiceEnv(base, live map[string]string, previewURL string) map[string][]byte {
	merged := map[string][]byte{}
	for k, v := range base {
		merged[k] = []byte(v)
	}
	for k, v := range live {
		if k == PreviewURLKey {
			continue
		}
		merged[k] = []byte(v)
	}
	if previewURL != "" {
		merged[PreviewURLKey] = []byte(previewURL)
	}
	return merged
}
