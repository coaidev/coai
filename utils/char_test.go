package utils

import (
	"reflect"
	"testing"
)

func TestExtractImagesBase64(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNgYGAAAAAEAAH2FzhVAAAAAElFTkSuQmCC"
	const imageURL = "data:image/png;base64," + png
	const before = "Summarize this PDF:\n"
	const after = "\nEnd of document."

	tests := []struct {
		name          string
		uri           string
		includeBase64 bool
		wantText      string
		wantImages    []string
	}{
		{"unknown MIME", "data:None;base64," + png, true, before + after, []string{imageURL}},
		{"missing MIME", "data:;base64," + png, true, before + after, []string{imageURL}},
		{"generic MIME", "data:application/octet-stream;base64," + png, true, before + after, []string{imageURL}},
		{"image MIME", imageURL, true, before + after, []string{imageURL}},
		{"plain text", "data:None;base64,aGVsbG8=", true, before + "data:None;base64,aGVsbG8=" + after, nil},
		{"invalid base64", "data:None;base64,====", true, before + "data:None;base64,====" + after, nil},
		{"base64 disabled", "data:None;base64," + png, false, before + "data:None;base64," + png + after, nil},
		{"empty", "", true, before + after, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content, images := ExtractImages(before+tt.uri+after, tt.includeBase64)
			if content != tt.wantText {
				t.Errorf("text = %q, want %q", content, tt.wantText)
			}
			if !reflect.DeepEqual(images, tt.wantImages) {
				t.Errorf("images = %q, want %q", images, tt.wantImages)
			}
		})
	}
}
