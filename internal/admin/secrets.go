package admin

// EncryptSecret seals one secret under a namespaced key id. The web-search
// settings reuse the same envelope as AI keys so there is one crypto path.
func (s *Service) EncryptSecret(secret, keyID string) (string, error) {
	return s.encrypt(secret, keyID)
}

// DecryptSecret opens a sealed secret and reports the human-readable label in
// the error, matching admin._decrypt.
func (s *Service) DecryptSecret(ciphertext, keyID, label string) (string, error) {
	return s.decrypt(ciphertext, keyID, label)
}

// EncryptionReady reports whether VIDORA_KEY_ENCRYPTION_KEY is usable.
func (s *Service) EncryptionReady() bool {
	_, err := s.cipher("")
	return err == nil
}
