package google

// ClientAccount and RefreshAccount are the credential slots written by DVK.
func ClientAccount(id string) string { return "conn:" + id + ":client" }

// RefreshAccount returns the keychain account for a Drive refresh token.
func RefreshAccount(id string) string { return "conn:" + id + ":refresh" }

// StoredClient is the OAuth client kept in the operating system's keychain.
type StoredClient struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}
