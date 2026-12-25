package condition

import (
	"errors"
	"fmt"
	"strings"
)

// expression is a parsed expression. Without an operator it is one value that counts
// as true or false; isEmpty and !isEmpty have no right side.
type expression struct {
	left  operand
	op    string
	right operand
}

// operand is a value in quotes, or a field, a number or a word without them.
type operand struct {
	text   string
	quoted bool
}

var operators = []string{"==", "!=", ">=", "<=", ">", "<"} // longer ones first

// Check reports why an expression cannot be evaluated.
func Check(expr string) error {
	_, err := parse(expr)
	return err
}

// Fields returns the parts of an expression that are not in quotes and can therefore
// name fields of the inputs.
func Fields(expr string) []string {
	e, err := parse(expr)
	if err != nil {
		return nil
	}
	var fields []string
	for _, o := range []operand{e.left, e.right} {
		if !o.quoted && o.text != "" {
			fields = append(fields, o.text)
		}
	}
	return fields
}

// parse splits an expression. Whatever it does not understand is an error: a
// condition that is read in another way than it was meant takes the wrong branch.
func parse(expr string) (e expression, err error) {
	rest := strings.TrimSpace(expr)
	for _, op := range []string{"!isEmpty", "isEmpty"} {
		field, ok := strings.CutSuffix(rest, op)
		if ok && field != "" && (isSpace(field[len(field)-1]) || field[len(field)-1] == '.') {
			e.op, rest = op, strings.TrimSuffix(field, ".")
			break
		}
	}

	if e.left, rest, err = readOperand(rest); err != nil {
		return e, err
	}
	if !e.left.quoted {
		if word, _, _ := strings.Cut(e.left.text, " "); word == "not" || strings.HasPrefix(word, "!") {
			return e, errors.New(`there is no "not", compare with != or == false`)
		}
	}
	if rest == "" {
		if e.op == "" && !e.left.quoted && strings.Contains(e.left.text, "=") {
			return e, errors.New("values are compared with ==")
		}
		return e, nil
	}
	if e.op != "" {
		return e, fmt.Errorf("%s belongs behind a single value", e.op)
	}

	if e.op = operatorAt(rest, 0); e.op == "" {
		return e, fmt.Errorf("%q cannot be read, expected an operator like ==", rest)
	}
	if e.right, rest, err = readOperand(rest[len(e.op):]); err != nil {
		return e, err
	}
	if rest != "" {
		return e, fmt.Errorf("%q is too much, an expression has one operator and no and/or; put a text into quotes", rest)
	}
	if (!e.left.quoted && strings.HasSuffix(e.left.text, "=")) || (!e.right.quoted && strings.HasPrefix(e.right.text, "=")) {
		return e, errors.New("unknown operator, there are ==, !=, >, <, >=, <= and contains")
	}
	return e, nil
}

// readOperand reads the value at the start of a text and returns what follows it.
func readOperand(text string) (o operand, rest string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return o, "", errors.New(`a value is missing, an empty text is ""`)
	}
	if quote := text[0]; quote == '"' || quote == '\'' {
		end := strings.IndexByte(text[1:], quote)
		if end < 0 {
			return o, "", fmt.Errorf("the quote in %s is not closed", text)
		}
		return operand{text: text[1 : end+1], quoted: true}, strings.TrimSpace(text[end+2:]), nil
	}

	end := 0
	var words strings.Builder // without what is inside of references
	for end < len(text) && operatorAt(text, end) == "" {
		if n := strings.IndexByte(text[end:], '}'); n > 0 && strings.HasPrefix(text[end:], "${") {
			end += n
		}
		words.WriteByte(text[end])
		end++
	}
	o.text = strings.TrimSpace(text[:end])
	if o.text == "" {
		return o, "", fmt.Errorf("a value is missing before %s", text)
	}
	for _, word := range strings.Fields(words.String()) {
		switch strings.ToLower(word) {
		case "and", "or", "&&", "||":
			return o, "", fmt.Errorf("there is no %q, use two tasks; put a text into quotes", word)
		}
	}
	return o, text[end:], nil
}

// operatorAt returns the operator at a position, or nothing.
func operatorAt(text string, i int) string {
	for _, op := range operators {
		if strings.HasPrefix(text[i:], op) {
			return op
		}
	}
	const contains = "contains"
	if after, ok := strings.CutPrefix(text[i:], contains); ok && (i == 0 || isSpace(text[i-1])) && after != "" && (isSpace(after[0]) || after[0] == '"' || after[0] == '\'') {
		return contains
	}
	return ""
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
