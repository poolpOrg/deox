// Known answers, written by a script and not by hand. `published` holds
// hashes that others published: the test vectors of Openwall's
// crypt_blowfish, as the test of PHP's crypt carries them, and those of
// OpenBSD's regression test and of the Python bcrypt library, from the
// test of that library, at costs up to 10. Each was checked again by the
// Python bcrypt package and, where it can be asked, by crypt(3) of the C
// library. `verifies` says whether the password is the one hashed, as
// OpenBSD defines the scheme: false for the two `$2a$` hashes that
// crypt_blowfish makes differently on purpose, as a countermeasure to
// its old sign-extension bug. `refused` holds the `$2x$` hashes, which
// only that bug explains. `grid` is computed by the Python package and
// confirmed by crypt(3): costs 4 to 8 with passwords of 0, 1, 55, 56, 71
// and 72 bytes, cut from the test input at 1000 with its zero bytes made
// 0x80, the salt cut at 2000 and further on for each.

struct Published {
    source: string
    password: string
    encoded: string
    verifies: bool
}

let published: [42]Published = [
    Published{ source: "openwall", password: "552a55", encoded: "$2a$05$CCCCCCCCCCCCCCCCCCCCC.E5YPO9kmyuRGyh0XouQYb4YMJKvyOeW", verifies: true },
    Published{ source: "openwall", password: "552a552a", encoded: "$2a$05$CCCCCCCCCCCCCCCCCCCCC.VGOzA784oUp/Z0DY336zx7pLYAy0lwK", verifies: true },
    Published{ source: "openwall", password: "552a552a55", encoded: "$2a$05$XXXXXXXXXXXXXXXXXXXXXOAcXxm9kjPGEMsLznoKqmqw7tc8WCx4a", verifies: true },
    Published{ source: "openwall", password: "303132333435363738396162636465666768696a6b6c6d6e6f707172737475767778797a4142434445464748494a4b4c4d4e4f505152535455565758595a303132333435363738396368617273206166746572203732206172652069676e6f726564", encoded: "$2a$05$abcdefghijklmnopqrstuu5s2v8.iXieOjg/.AySBTTZIIVFJeBui", verifies: true },
    Published{ source: "openwall", password: "ffffa3", encoded: "$2y$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e", verifies: true },
    Published{ source: "openwall", password: "ffffa3", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.nqd1wy.pTMdcvrRWxyiGL2eMz.2a85.", verifies: false },
    Published{ source: "openwall", password: "ffffa3", encoded: "$2b$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e", verifies: true },
    Published{ source: "openwall", password: "a3", encoded: "$2y$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq", verifies: true },
    Published{ source: "openwall", password: "a3", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq", verifies: true },
    Published{ source: "openwall", password: "a3", encoded: "$2b$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq", verifies: true },
    Published{ source: "openwall", password: "ffa33334ffffffa3333435", encoded: "$2y$05$/OK.fbVrR/bpIqNJ5ianF.o./n25XVfn6oAPaUvHe.Csk4zRfsYPi", verifies: true },
    Published{ source: "openwall", password: "ffa33334ffffffa3333435", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.ZC1JEJ8Z4gPfpe1JOr/oyPXTWl9EFd.", verifies: false },
    Published{ source: "openwall", password: "ffa3333435", encoded: "$2y$05$/OK.fbVrR/bpIqNJ5ianF.nRht2l/HRhr6zmCp9vYUvvsqynflf9e", verifies: true },
    Published{ source: "openwall", password: "ffa3333435", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.nRht2l/HRhr6zmCp9vYUvvsqynflf9e", verifies: true },
    Published{ source: "openwall", password: "a36162", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.6IflQkJytoRVc1yuaNtHfiuq.FRlSIS", verifies: true },
    Published{ source: "openwall", password: "a36162", encoded: "$2y$05$/OK.fbVrR/bpIqNJ5ianF.6IflQkJytoRVc1yuaNtHfiuq.FRlSIS", verifies: true },
    Published{ source: "openwall", password: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa6368617273206166746572203732206172652069676e6f72656420617320757375616c", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.swQOIzjOiJ9GHEPuhEkvqrUyvWhEMx6", verifies: true },
    Published{ source: "openwall", password: "aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55aa55", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.R9xrDjiycxMbQE2bp.vgqlYpW5wx2yy", verifies: true },
    Published{ source: "openwall", password: "55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff55aaff", encoded: "$2a$05$/OK.fbVrR/bpIqNJ5ianF.9tQZzcJfm3uj2NvJ/n5xkhpqLrMpWCe", verifies: true },
    Published{ source: "openwall", password: "", encoded: "$2a$05$CCCCCCCCCCCCCCCCCCCCC.7uG0VCzI2bS7j6ymqJi9CdcdxiRTWNy", verifies: true },
    Published{ source: "pyca", password: "4b6b344451754d4d665a4c396f", encoded: "$2b$04$cVWp4XaNU8a4v1uMRum2SO026BWLIoQMD/TXg5uZV.0P.uO8m3YEm", verifies: true },
    Published{ source: "pyca", password: "39496552586d6e47784d596273", encoded: "$2b$04$pQ7gRO7e6wx/936oXhNjrOUNOHL1D0h1N2IDbJZYs.1ppzSof6SPy", verifies: true },
    Published{ source: "pyca", password: "785651566277613153304d3872", encoded: "$2b$04$SQe9knOzepOVKoYXo9xTteNYr6MBwVz4tpriJVe3PNgYufGIsgKcW", verifies: true },
    Published{ source: "pyca", password: "5a66677232364c576432325a61", encoded: "$2b$04$eH8zX.q5Q.j2hO1NkVYJQOM6KxntS/ow3.YzVmFrE4t//CoF4fvne", verifies: true },
    Published{ source: "pyca", password: "54673464614332376570464245", encoded: "$2b$04$ahiTdwRXpUG2JLRcIznxc.s1.ydaPGD372bsGs8NqyYjLY1inG5n2", verifies: true },
    Published{ source: "pyca", password: "786851504d6d776835414c7a57", encoded: "$2b$04$nQn78dV0hGHf5wUBe0zOFu8n07ZbWWOKoGasZKRspZxtt.vBRNMIy", verifies: true },
    Published{ source: "pyca", password: "35396a65386835476a37317467", encoded: "$2b$04$cvXudZ5ugTg95W.rOjMITuM1jC0piCl3zF5cmGhzCibHZrNHkmckG", verifies: true },
    Published{ source: "pyca", password: "77543466484a61324e39575357", encoded: "$2b$04$YYjtiq4Uh88yUsExO0RNTuEJ.tZlsONac16A8OcLHleWFjVawfGvO", verifies: true },
    Published{ source: "pyca", password: "75536746526e51644f676d3453", encoded: "$2b$04$WLTjgY/pZSyqX/fbMbJzf.qxCeTMQOzgL.CimRjMHtMxd/VGKojMu", verifies: true },
    Published{ source: "pyca", password: "744550744a5a58757231365667", encoded: "$2b$04$2moPs/x/wnCfeQ5pCheMcuSJQ/KYjOZG780UjA/SiR.KsYWNrC7SG", verifies: true },
    Published{ source: "pyca", password: "7676686f3843366e6c5666394b", encoded: "$2b$04$HrEYC/AQ2HS77G78cQDZQ.r44WGcruKw03KHlnp71yVQEwpsi3xl2", verifies: true },
    Published{ source: "pyca", password: "35617543435939627930527566", encoded: "$2b$04$vVYgSTfB8KVbmhbZE/k3R.ux9A0lJUM4CZwCkHI9fifke2.rTF7MG", verifies: true },
    Published{ source: "pyca", password: "4774546b5236716e32514f5a57", encoded: "$2b$04$JfoNrR8.doieoI8..F.C1OQgwE3uTeuardy6lw0AjALUzOARoyf2m", verifies: true },
    Published{ source: "pyca", password: "7a4b6f38766446536e6a583066", encoded: "$2b$04$HP3I0PUs7KBEzMBNFw7o3O7f/uxaZU7aaDot1quHMgB2yrwBXsgyy", verifies: true },
    Published{ source: "pyca", password: "49395666596c61634a6977694b", encoded: "$2b$04$xnFVhJsTzsFBTeP3PpgbMeMREb6rdKV9faW54Sx.yg9plf4jY8qT6", verifies: true },
    Published{ source: "pyca", password: "5646504f3759586e485162514f", encoded: "$2b$04$WQp9.igoLqVr6Qk70mz6xuRxE0RttVXXdukpR9N54x17ecad34ZF6", verifies: true },
    Published{ source: "pyca", password: "5644783542647866787374596b", encoded: "$2b$04$xgZtlonpAHSU/njOCdKztOPuPFzCNVpB4LGicO4/OGgHv.uKHkwsS", verifies: true },
    Published{ source: "pyca", password: "64456536586656477272665348", encoded: "$2b$04$2Siw3Nv3Q/gTOIPetAyPr.GNj3aO0lb1E5E9UumYGKjP9BYqlNWJe", verifies: true },
    Published{ source: "pyca", password: "6354543045414664774a694c6e", encoded: "$2b$04$7/Qj7Kd8BcSahPO4khB8me4ssDJCW3r4OGYqPF87jxtrSyPj5cS5m", verifies: true },
    Published{ source: "pyca", password: "4a386548554475784242353230", encoded: "$2b$04$VvlCUKbTMjaxaYJ.k5juoecpG/7IzcH1AkmqKi.lIZMVIOLClWAk.", verifies: true },
    Published{ source: "pyca", password: "7d3eb3fef18ba0e628a24c7a71c3507fccc8627bf914f6f660814735ec1d8710bfa7e17d49372096df63f2bfb35668df4d8871f7ff1b827e7a13dde98400dd34", encoded: "$2b$10$keO.ZZs22YtygVF6BLfhGOI/JjshJYPp8DZsUtym6mJV2Eha2Hdd.", verifies: true },
    Published{ source: "pyca", password: "67370d01f3d4d0a94a425e18003750b24ec71cee872683438be818c53e86142fd6cc1c4aded76978ebde4fefe169accb039676312720d6402e6da521a0efc028", encoded: "$2a$04$tecY.9ylRInW/rAAzXCXPOOlyYeCNzmNTzPDNSIFztFMKbvs/s5XG", verifies: true },
]

let refused: [8]Published = [
    Published{ source: "openwall", password: "a3", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e", verifies: false },
    Published{ source: "openwall", password: "ffffa3", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e", verifies: false },
    Published{ source: "openwall", password: "31a3333435", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.o./n25XVfn6oAPaUvHe.Csk4zRfsYPi", verifies: false },
    Published{ source: "openwall", password: "ffa3333435", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.o./n25XVfn6oAPaUvHe.Csk4zRfsYPi", verifies: false },
    Published{ source: "openwall", password: "ffa33334ffffffa3333435", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.o./n25XVfn6oAPaUvHe.Csk4zRfsYPi", verifies: false },
    Published{ source: "openwall", password: "a36162", encoded: "$2x$05$/OK.fbVrR/bpIqNJ5ianF.6IflQkJytoRVc1yuaNtHfiuq.FRlSIS", verifies: false },
    Published{ source: "openwall", password: "d191", encoded: "$2x$05$6bNw2HLQYeqHYyBfLMsv/OiwqTymGIGzFsA4hOTWebfehXHNprcAS", verifies: false },
    Published{ source: "openwall", password: "d0c1d2cfccd8", encoded: "$2x$05$6bNw2HLQYeqHYyBfLMsv/O9LIGgn8OMzuDoHfof8AQimSGfcSWxnS", verifies: false },
]

struct Cell {
    cost: size
    password: size
    salt: size
    encoded: string
}

let grid: [30]Cell = [
    Cell{ cost: 4, password: 0, salt: 2000, encoded: "$2b$04$Y3Qm9UGMETG9EoOBiMxzy.qv9ziVnZB5u14F3z7OukB.mb8O9XLVe" },
    Cell{ cost: 4, password: 1, salt: 2016, encoded: "$2b$04$NmEPskeJrnqkaHoU2wNORuYhoqoe9tnGRxW62.7/mc424MDgWMY/O" },
    Cell{ cost: 4, password: 55, salt: 2032, encoded: "$2b$04$O3dqv6yQtx1KpJcICIa3uebUwmmPAf34vlBvH2.wXtbqt59k3BsFC" },
    Cell{ cost: 4, password: 56, salt: 2048, encoded: "$2b$04$kmGKCyrzIBmkGlx5uK/6buLr7yMvfngxzzgaqyf7M2Hn4V5o6o5L6" },
    Cell{ cost: 4, password: 71, salt: 2064, encoded: "$2b$04$2eETQ2z0wrJRNgOHLxM0vOA9HcVtkhk9FdQJ7psZeSJP.wG5Yqz5m" },
    Cell{ cost: 4, password: 72, salt: 2080, encoded: "$2b$04$hdDNW2XcLfXpilfhoi8ejuWndvEUNyEmB4Ds3EYNw8C2WlN6FJAIG" },
    Cell{ cost: 5, password: 0, salt: 2096, encoded: "$2b$05$JEBzJZwHflFN43pbfeHj..D9pSE7atHAudT8Kim9SGljUoP0vYdsG" },
    Cell{ cost: 5, password: 1, salt: 2112, encoded: "$2b$05$vXyF23v3IC/2Vrh7wsPtw.gIXa5JjshjEHlClr8QY.06IkygR6rTC" },
    Cell{ cost: 5, password: 55, salt: 2128, encoded: "$2b$05$EyUTsalgrDtKT1wJSCm19u1tCxM/zWlXqDym5r2x1rEdkolnZm1nq" },
    Cell{ cost: 5, password: 56, salt: 2144, encoded: "$2b$05$/jaTZ0k7sYrkonmeFzWRg.2fDEidFWWYNDMBbyTMEpRLUa2mccLyG" },
    Cell{ cost: 5, password: 71, salt: 2160, encoded: "$2b$05$tCKt1FfXhJbqnsM2tOSKq.bD5GrUkVTKk42nSEblYf8LbwXXTE.0W" },
    Cell{ cost: 5, password: 72, salt: 2176, encoded: "$2b$05$HtgMfPfkERFdF1DBcyEls.kn97gAZAGv2fdvwqgwaq7rWMlPKC47W" },
    Cell{ cost: 6, password: 0, salt: 2192, encoded: "$2b$06$JdQvH76JrW5kenqvwtE5Xu.TBOdUdfxmDqCWPFxbWrS6m3eWWmnhe" },
    Cell{ cost: 6, password: 1, salt: 2208, encoded: "$2b$06$Bzg4Qwtw4myh3qGCfOW6lO245Sh0A7fEUYuG66Rrsc9uUqshNF0IS" },
    Cell{ cost: 6, password: 55, salt: 2224, encoded: "$2b$06$ntK9yUrXRa6AEQNgP3.N1.X18/NYWA.0dVq3pMnCKGzE4X8pvOWge" },
    Cell{ cost: 6, password: 56, salt: 2240, encoded: "$2b$06$uDaVf1WiPUCFqYWhrqlU2.zS1FYC8XGmiiqBlLYIxnM806/PV3z76" },
    Cell{ cost: 6, password: 71, salt: 2256, encoded: "$2b$06$ZcGtq7ln3iydFI9ezwhEIO8wpnpzYpeqVgIdxex67I6EE5qjEw3P2" },
    Cell{ cost: 6, password: 72, salt: 2272, encoded: "$2b$06$RbbUngOBrQ9vqs0DVFDshu4xAEi5tfH.ChLwIy/tEijniQ.1zUYFi" },
    Cell{ cost: 7, password: 0, salt: 2288, encoded: "$2b$07$2ESLQh4gfJyruQff7KQQxe9vPUksaOzvIvdf2AQwaGp7U/aPrwhQe" },
    Cell{ cost: 7, password: 1, salt: 2304, encoded: "$2b$07$0p7Zr5FZMUBbmPaxkotvEua2yQh1N3si.PYUVEakIyq.gsCSzfZlG" },
    Cell{ cost: 7, password: 55, salt: 2320, encoded: "$2b$07$ZwQWseAxmpsxuQk94R.YpeqjtjiE1sbg1efTbxn9TN4CpKfLn6Wb." },
    Cell{ cost: 7, password: 56, salt: 2336, encoded: "$2b$07$nNi9Zs63PSDZsTrYXsa8UOuTEsEYfy9DVoeEwJif6eqvK1JLo1jaS" },
    Cell{ cost: 7, password: 71, salt: 2352, encoded: "$2b$07$mK1/v7oLJaRJUeH4zeB3COpPENgcYarp2TxUWtbdbg412aQLNZR6y" },
    Cell{ cost: 7, password: 72, salt: 2368, encoded: "$2b$07$8VLOGuJxtuINs4HIgjineuLWuIP2OURgU.Rs43PQIC7R..z.y.y8O" },
    Cell{ cost: 8, password: 0, salt: 2384, encoded: "$2b$08$Ae8v07xifhmfRZezqGk6mOv6C0JHuOt68SN1xswVYHJFp6PPWwA5C" },
    Cell{ cost: 8, password: 1, salt: 2400, encoded: "$2b$08$NACLyUOb/Jav4Wr2nNf7LOlSE.A3PGFEG.jU7nYN/Vm0D5mOz18ze" },
    Cell{ cost: 8, password: 55, salt: 2416, encoded: "$2b$08$Un5A/Ekve0R21uEzN8ZkZuySSjPrXBFvFVfY4dcy/DuJgR7KAbvJC" },
    Cell{ cost: 8, password: 56, salt: 2432, encoded: "$2b$08$2tirEcCS2zgJA0f8HmFyaewJv7efVlusM5OnVpd8XaXLL4DJACRnW" },
    Cell{ cost: 8, password: 71, salt: 2448, encoded: "$2b$08$SRUB7BewZUuj1CpkFtRs5.UxsIgSmjXUBkzsDUKeglEM7CXDQps02" },
    Cell{ cost: 8, password: 72, salt: 2464, encoded: "$2b$08$b9UWN3v1l6H7ZByVT1O9lesJXhXtARAaMqSIBmyYgM7iihmEnXJIu" },
]
