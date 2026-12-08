package srm

import (
	"bytes"
	"crypto/cipher"
	"crypto/des"
	"crypto/sha1"
	"errors"
)

const pinBlockSize = 32

// PinBlock encrypts the challenge with the key that derived from the PIN,
// the result is sent to the card to verify the PIN.
//
// The key is 32 bytes of 00..1F, then put each 4 bytes of SHA-1(PIN padded with FF to 32 bytes)
// at the offset 0, 7, 14, 21 and 28. The challenge is zero padded to 32 bytes and encrypted
// 3 times with 2 key 3DES CBC, each time uses 16 bytes of the key as K1, K2 and uses K1 as K3.
func PinBlock(pin []byte, challenge []byte) ([]byte, error) {
	if len(pin) == 0 || len(pin) > pinBlockSize {
		return nil, errors.New("ความยาว PIN ไม่ถูกต้อง")
	}
	padded := bytes.Repeat([]byte{0xFF}, pinBlockSize)
	copy(padded, pin)
	hash := sha1.Sum(padded)

	key := make([]byte, pinBlockSize)
	for i := range key {
		key[i] = byte(i)
	}
	for round := 0; round < 5; round++ {
		copy(key[7*round:7*round+4], hash[4*round:4*round+4])
	}

	block := make([]byte, pinBlockSize)
	copy(block, challenge)
	for i := 0; i <= 16; i += 8 {
		desKey := make([]byte, 24)
		copy(desKey, key[i:i+8])
		copy(desKey[8:], key[i+8:i+16])
		copy(desKey[16:], key[i:i+8])
		tripleDes, err := des.NewTripleDESCipher(desKey)
		if err != nil {
			return nil, err
		}
		cipher.NewCBCEncrypter(tripleDes, make([]byte, des.BlockSize)).CryptBlocks(block, block)
	}
	return block, nil
}
