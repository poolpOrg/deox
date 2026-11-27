;; The park of a WebAssembly build's tasks (deox_tasks.c), merged into
;; the program after Asyncify. A task that parks calls it: it starts the
;; unwind that takes the task's frames back to the scheduler. When the
;; scheduler runs the task again, the rewind calls it a second time, as
;; Asyncify calls an import that unwound, and it stops the rewind: the
;; task goes on from the park.
(module
  (import "prog" "asyncify_get_state" (func $state (result i32)))
  (import "prog" "asyncify_start_unwind" (func $start_unwind (param i32)))
  (import "prog" "asyncify_stop_rewind" (func $stop_rewind))
  (func (export "park") (param $frames i32)
    (if (i32.eq (call $state) (i32.const 2))
      (then (call $stop_rewind))
      (else (call $start_unwind (local.get $frames))))))
