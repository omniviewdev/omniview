package organization

import "strings"

// Order is a place in a list that a person put in order: texts that compare as the places do. A place between two others is a longer text, so that
// no other item of the list is written when one moves.
type Order string

const (
	orderDigits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	// orderWidth is how many digits the places at the ends of a list are counted in.
	orderWidth = 5
	orderStart = "V0000"
)

// orderAfter is a place after last, the last of a list, and the first place of a list that has none.
func orderAfter(last Order) Order {
	if last == "" {
		return orderStart
	}
	return orderNext(last, 1, "")
}

// orderBefore is a place before first, the first of a list.
func orderBefore(first Order) Order { return orderNext(first, -1, first) }

// orderNext counts one step from the leading digits of a place. Where there is no step left, it is a place between the two.
func orderNext(at Order, step int, end Order) Order {
	digits := []byte(string(at) + strings.Repeat(orderDigits[:1], orderWidth))[:orderWidth]
	for i := orderWidth - 1; i >= 0; i-- {
		next := digitAt(string(digits), i) + step
		if next >= 0 && next < len(orderDigits) {
			digits[i] = orderDigits[next]
			if step < 0 && strings.Trim(string(digits), orderDigits[:1]) == "" {
				break // Nothing sorts before the place of all zeros.
			}
			return Order(digits)
		}
		digits[i] = orderDigits[(next+len(orderDigits))%len(orderDigits)]
	}
	if step < 0 {
		return orderBetween("", end)
	}
	return orderBetween(at, "")
}

// orderBetween is a place after a and before b. An empty a is the start of all places, an empty b their end.
func orderBetween(a, b Order) Order {
	var out []byte
	for i := 0; ; i++ {
		if i >= len(b) {
			b = ""
		}
		low, high := digitAt(string(a), i), len(orderDigits)
		if b != "" {
			high = digitAt(string(b), i)
		}
		if high-low > 1 {
			return Order(append(out, orderDigits[(low+high)/2]))
		}
		out = append(out, orderDigits[low])
		if high > low {
			b = "" // What follows is before b whatever it is.
		}
	}
}

// digitAt is the digit of a place at i, zero past its end and for a character that is no digit.
func digitAt(at string, i int) int {
	if i >= len(at) {
		return 0
	}
	return max(strings.IndexByte(orderDigits, at[i]), 0)
}
