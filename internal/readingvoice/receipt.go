package readingvoice

const MaxSavedReceiptBytes = 4096

// SavedReceipt stores metering and integrity metadata alongside the immutable
// saved MP3. The receipt can exist before its audio object finishes uploading.
type SavedReceipt struct {
	Size        int64
	SHA256      string
	FailureCode string
	ElapsedMS   int64
	Estimated   int64
	Reported    *int64
	HTTPStatus  int
	ProviderID  string
}
