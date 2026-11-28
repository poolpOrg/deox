fn worker(jobs: chan int) {
    for job in jobs {
        print(f"job {job}")
    }
}

fn main() {
    let jobs = chan int(4)
    spawn worker(jobs)
    jobs <- 1
    close(jobs)
}
