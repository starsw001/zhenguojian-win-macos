package licensing

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// TestWindowsMachineFingerprintStable 验证「Windows Machine Fingerprint Stable」回归场景。
func TestWindowsMachineFingerprintStable(t *testing.T) {
	first, err := machineHash()
	if err != nil {
		t.Fatal(err)
	}
	second, err := machineHash()
	if err != nil || len(first) != 64 || first != second {
		t.Fatal("Windows machine fingerprint is not stable")
	}
}

func TestWindowsMachineDigestFallsBackWhenSMBIOSUUIDIsMissing(t *testing.T) {
	guid := "{01234567-89AB-CDEF-0123-456789ABCDEF}"
	fallback, err := machineDigest(guid, nil)
	if err != nil || len(fallback) != 64 {
		t.Fatalf("missing SMBIOS UUID did not use the compatible digest: %q %v", fallback, err)
	}
	invalid := make([]byte, 40)
	other, err := machineDigest("  "+guid+"  ", invalid)
	if err != nil || other != fallback {
		t.Fatal("compatible machine digest is not stable")
	}
	table := make([]byte, 8+25+2)
	binary.LittleEndian.PutUint32(table[4:8], 27)
	table[8], table[9] = 1, 25
	for index := 0; index < 16; index++ {
		table[16+index] = byte(index + 1)
	}
	legacy, err := machineDigest(guid, table)
	if err != nil || legacy == fallback {
		t.Fatal("valid SMBIOS UUID did not retain the original fingerprint path")
	}
	uuid, _ := smbiosUUID(table)
	expected := sha256.Sum256([]byte("guoapp-license-v1\x00" + "{01234567-89ab-cdef-0123-456789abcdef}" + "\x00" + hex.EncodeToString(uuid)))
	if legacy != hex.EncodeToString(expected[:]) {
		t.Fatal("valid SMBIOS UUID changed the existing license fingerprint")
	}
}
