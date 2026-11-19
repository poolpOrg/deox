fn main() {
    var log = List[string]()
    let done = chan ()()
    spawn fn() {
        log.push("from the task")
        done <- ()
    }
    discard <-done
    print(f"{log.len()}")
}
