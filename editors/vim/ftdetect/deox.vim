" deoxlang source files end in .dx.
autocmd BufRead,BufNewFile *.dx setfiletype deox
" So is a script without the suffix whose #! line runs deox.
autocmd BufRead,BufNewFile * if getline(1) =~# '^#!.*\<deox\>' | setfiletype deox | endif
