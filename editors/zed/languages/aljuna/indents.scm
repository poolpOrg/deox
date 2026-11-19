; Indentation, in Zed's captures: what lies between a pair of brackets
; is one level in, and the closing one ends it.
(_ "{" "}" @end) @indent
(_ "[" "]" @end) @indent
(_ "(" ")" @end) @indent

; A case's statements sit one level below it.
(select_case) @indent
(default_case) @indent
