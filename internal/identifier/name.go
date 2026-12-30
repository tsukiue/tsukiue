package identifier

import (
	"fmt"
	"math/rand/v2"
)

func NewName() string {
	return fmt.Sprintf(
		"%s-%s",
		adjectives[rand.IntN(len(adjectives))],
		nouns[rand.IntN(len(nouns))],
	)
}
