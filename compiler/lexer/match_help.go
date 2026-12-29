package lexer

// The lexer keeps the tokens preceding its first error. Inspect only
// that prefix, so recognizing a match placeholder adds no parsing pass.
func matchPlaceholder(tokens []Token) bool {
	end := len(tokens)
	start := end
	if start > 0 && tokens[start-1].Kind == "(" {
		start--
		if start == 0 || tokens[start-1].Kind != Identifier {
			return false
		}
		start--
	}
	for start >= 2 && tokens[start-1].Kind == "." && tokens[start-2].Kind == Identifier {
		start -= 2
	}
	if start > 0 && tokens[start-1].Kind == NL {
		start--
	} else if start == end && start > 0 && tokens[start-1].Kind != "{" {
		return false
	}

	// Skip complete earlier arms to find the brace that contains this one.
	depth := 0
	for i := start - 1; i >= 0; i-- {
		switch tokens[i].Kind {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth > 0 {
				depth--
			} else {
				return tokens[i].Kind == "{" && matchHeader(tokens[:i])
			}
		}
	}
	return false
}

func matchHeader(tokens []Token) bool {
	depth := 0
	for i := len(tokens) - 1; i >= 0; i-- {
		switch tokens[i].Kind {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth == 0 {
				return false
			}
			depth--
		case NL:
			if depth == 0 {
				return false
			}
		case "match":
			if depth == 0 {
				return i == 0 || tokens[i-1].Kind == NL || tokens[i-1].Kind == "{"
			}
		}
	}
	return false
}
