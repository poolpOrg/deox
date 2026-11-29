// The dot product of two vectors of 4096 numbers, stored as f16, bf16
// and f32 and computed in f32, eight accumulators wide; see c/dot.c.
// Stable Rust has neither f16 nor bf16, so each is its 16 bits, widened
// by hand as the `half` crate does where the hardware does not.

const N: usize = 4096;

fn noise(seed: u64) -> Vec<f32> {
    let mut s = seed;
    (0..N)
        .map(|_| {
            s = s.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
            (((s >> 33) % 127) as f32 - 63.0) / 64.0
        })
        .collect()
}

// Exact for these values: zeros and normal numbers that fit in f16.
fn to_f16(x: f32) -> u16 {
    let u = x.to_bits();
    let sign = (u >> 16) & 0x8000;
    let e = (u >> 23) & 0xff;
    if e == 0 {
        return sign as u16;
    }
    (sign | ((e - 112) << 10) | ((u >> 13) & 0x3ff)) as u16
}

fn of_f16(h: u16) -> f32 {
    let sign = ((h as u32) & 0x8000) << 16;
    let e = ((h >> 10) & 0x1f) as u32;
    let m = (h & 0x3ff) as u32;
    if e == 0 {
        let v = m as f32 / 16777216.0;
        return if sign != 0 { -v } else { v };
    }
    if e == 31 {
        return f32::from_bits(sign | 0x7f80_0000 | (m << 13));
    }
    f32::from_bits(sign | ((e + 112) << 23) | (m << 13))
}

fn to_bf16(x: f32) -> u16 {
    (x.to_bits() >> 16) as u16 // exact for these values
}

fn of_bf16(h: u16) -> f32 {
    f32::from_bits((h as u32) << 16)
}

fn dot(a: &[u16], b: &[u16], widen: impl Fn(u16) -> f32) -> f32 {
    let mut acc = [0f32; 8];
    for (x, y) in a.chunks_exact(8).zip(b.chunks_exact(8)) {
        for j in 0..8 {
            acc[j] += widen(x[j]) * widen(y[j]);
        }
    }
    acc.iter().sum()
}

fn dot_f32(a: &[f32], b: &[f32]) -> f32 {
    let mut acc = [0f32; 8];
    for (x, y) in a.chunks_exact(8).zip(b.chunks_exact(8)) {
        for j in 0..8 {
            acc[j] += x[j] * y[j];
        }
    }
    acc.iter().sum()
}

fn main() {
    let reps: usize = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(100000);
    let mut a32 = noise(1);
    let b32 = noise(2);
    let mut a16: Vec<u16> = a32.iter().map(|&x| to_f16(x)).collect();
    let b16: Vec<u16> = b32.iter().map(|&x| to_f16(x)).collect();
    let mut abf: Vec<u16> = a32.iter().map(|&x| to_bf16(x)).collect();
    let bbf: Vec<u16> = b32.iter().map(|&x| to_bf16(x)).collect();
    let (mut t16, mut tbf, mut t32) = (0i64, 0i64, 0i64);
    for r in 0..reps {
        let j = r % N;
        a16[j] ^= 0x8000;
        abf[j] ^= 0x8000;
        a32[j] = -a32[j];
        t16 += (dot(&a16, &b16, of_f16) * 4096.0) as i64;
        tbf += (dot(&abf, &bbf, of_bf16) * 4096.0) as i64;
        t32 += (dot_f32(&a32, &b32) * 4096.0) as i64;
    }
    println!("dot {} x {}: f16 {} bf16 {} f32 {}", N, reps, t16, tbf, t32);
}
