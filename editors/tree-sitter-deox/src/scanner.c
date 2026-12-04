// The external scanner of the deoxlang grammar: one token, the line
// break that ends a statement (grammar.js, _line_break). It is a line
// break in a parse state that accepts one, unless the next line that
// holds code begins with a selector's dot, which continues the
// expression (SYNTAX.md §2). Blank lines between are passed over; `..`
// and `..=` are not a selector.

#include "tree_sitter/parser.h"

enum TokenType { LINE_BREAK };

void *tree_sitter_deox_external_scanner_create(void) { return NULL; }
void tree_sitter_deox_external_scanner_destroy(void *payload) { (void)payload; }
unsigned tree_sitter_deox_external_scanner_serialize(void *payload, char *buffer) {
  (void)payload;
  (void)buffer;
  return 0;
}
void tree_sitter_deox_external_scanner_deserialize(void *payload, const char *buffer, unsigned length) {
  (void)payload;
  (void)buffer;
  (void)length;
}

bool tree_sitter_deox_external_scanner_scan(void *payload, TSLexer *lexer, const bool *valid_symbols) {
  (void)payload;
  if (!valid_symbols[LINE_BREAK]) {
    return false;
  }
  while (lexer->lookahead == ' ' || lexer->lookahead == '\t' || lexer->lookahead == '\r') {
    lexer->advance(lexer, true);
  }
  if (lexer->lookahead != '\n') {
    return false;
  }
  lexer->advance(lexer, false);
  lexer->mark_end(lexer);
  while (lexer->lookahead == ' ' || lexer->lookahead == '\t' || lexer->lookahead == '\r' || lexer->lookahead == '\n') {
    lexer->advance(lexer, false);
  }
  if (lexer->lookahead == '.') {
    lexer->advance(lexer, false);
    if (lexer->lookahead != '.') {
      return false;
    }
  }
  lexer->result_symbol = LINE_BREAK;
  return true;
}
