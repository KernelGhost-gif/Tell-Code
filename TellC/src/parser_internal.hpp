#pragma once
#include "tell/parser.hpp"

namespace tell {
struct Token {
    std::string text;
    Location loc;
    enum Kind { Word, Number, String, Symbol, End } kind;
};

// A Metal expression occupies [first, end) in the shared token sequence.
struct PreparedExpression {
    size_t first, end;
    std::unique_ptr<Expr> tree;
};

// The lexer supplies an End token after the last source token.
Program parse_tokens(std::vector<Token> tokens, std::vector<PreparedExpression> expressions = {});
}
