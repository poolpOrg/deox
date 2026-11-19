; The expression between the braces of an f-string needs no injection:
; the grammar parses it in place, as (interpolation expression: ...), so
; it is highlighted, folded and selected like any other expression.

; Comments go to the comment grammar where an editor has one, for
; TODO, FIXME and links.
((comment) @injection.content
  (#set! injection.language "comment"))
