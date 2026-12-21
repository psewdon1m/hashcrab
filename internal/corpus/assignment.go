package corpus

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
)

func Assign(seed, stratum string, stableIDs []string) ([]Assignment, error) {
	if seed == "" || stratum == "" {
		return nil, fmt.Errorf("seed and stratum are required")
	}
	if len(stableIDs) != 6 {
		return nil, fmt.Errorf("stratum %s has %d pages, want 6", stratum, len(stableIDs))
	}
	ids := append([]string(nil), stableIDs...)
	sort.Strings(ids)
	sort.SliceStable(ids, func(i, j int) bool {
		return shuffleKey(seed, stratum, ids[i]) < shuffleKey(seed, stratum, ids[j])
	})
	result := make([]Assignment, 0, 6)
	for i, id := range ids {
		treatment := "gateway"
		if i < 2 {
			treatment = "base"
		} else if i < 4 {
			treatment = "machine"
		}
		sum := sha256.Sum256([]byte(seed + "\x00" + stratum + "\x00" + id + "\x00" + treatment))
		result = append(result, Assignment{
			PageID: id, StratumID: stratum, TreatmentID: treatment,
			AssignmentHash: hex.EncodeToString(sum[:]),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PageID < result[j].PageID })
	return result, nil
}

func shuffleKey(seed, stratum, id string) string {
	mac := hmac.New(sha256.New, []byte(seed))
	mac.Write([]byte(stratum))
	mac.Write([]byte{0})
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil))
}
