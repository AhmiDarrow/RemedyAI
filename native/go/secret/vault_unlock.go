package secret

import "golang.org/x/crypto/argon2"

// DeriveVaultUnlock derives the version-one vault passphrase verifier.
func DeriveVaultUnlock(passphrase, salt []byte) []byte {
	return argon2.IDKey(passphrase, salt, 3, 64*1024, 4, 32)
}
