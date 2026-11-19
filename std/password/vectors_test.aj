// Stored hash strings made by other libraries, written by a script and
// not by hand, each made by one library and checked by another before
// it was written: Argon2 strings by the encoder of the reference
// implementation, through argon2-cffi, checked by passlib; scrypt
// strings by passlib, their hashes compared with hashlib.scrypt; bcrypt
// strings by the Python bcrypt package, checked by crypt(3) and by
// passlib's bcrypt in Python; PBKDF2 strings by passlib, their hashes
// compared with hashlib.pbkdf2_hmac. The parameters are small. The
// password is in hex.

struct Stored {
    scheme: string
    password: string
    encoded: string
}

let stored: [42]Stored = [
    Stored{ scheme: "argon2id", password: "", encoded: "$argon2id$v=19$m=8,t=1,p=1$a5So/WIOGVI/GqQDkOz10A$NFPcpH5X81vT4CrXR/B1O/7mvVI2UtSDVAEWV2ylfYw" },
    Stored{ scheme: "argon2id", password: "7077", encoded: "$argon2id$v=19$m=64,t=2,p=2$PoGRumgLtpsmcJqW4yPQTw$VS/6b67Jze/kdjs11EMA7aMlhjY2YPO/tRcPUv/kw08" },
    Stored{ scheme: "argon2id", password: "70c3a4737377c3b6726420e29883", encoded: "$argon2id$v=19$m=100,t=3,p=3$Q5fsx80Svz0$7xfneGK3G6TnQNU4ZH0fdw" },
    Stored{ scheme: "argon2id", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$argon2id$v=19$m=256,t=1,p=4$zKy3ihCnOcKaggwTS3UoOiYifPvAwHx34gGVS412ytI$eVthLasWKhwOfF45s9EkFyQQ6zDdHJJMXljlT9vovrDWNSkA3ItFmxdSEiGINYBAzCetCNFaGE8gSc7TlgULdg" },
    Stored{ scheme: "argon2id", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$argon2id$v=19$m=37,t=2,p=1$0z4kCTcztsWN8U8$dz00wg" },
    Stored{ scheme: "argon2id", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$argon2id$v=19$m=64,t=1,p=1$Y4ZeNhZrknhjqk+glyxg9Q$NnL4E/GPVCS+iy0TKNSYYvieo6qk4ALwjYfDpcEjsXD7" },
    Stored{ scheme: "argon2i", password: "", encoded: "$argon2i$v=19$m=8,t=1,p=1$LbyJhnHP65rdhgJlAMWdBw$xicJz/wgAvATUasrZ2qLkSftU2sfK14aPNkePfdg7xQ" },
    Stored{ scheme: "argon2i", password: "7077", encoded: "$argon2i$v=19$m=64,t=2,p=2$45x5KEB4Xtj9yuRvyBtFlQ$be/qNF6HQQEk2OZPsrVhF7bRIs3qnFQTGvDYZDCeX8M" },
    Stored{ scheme: "argon2i", password: "70c3a4737377c3b6726420e29883", encoded: "$argon2i$v=19$m=100,t=3,p=3$ucnitFvMV3w$0cwK/v7OzG7WbPwKoBtxAQ" },
    Stored{ scheme: "argon2i", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$argon2i$v=19$m=256,t=1,p=4$i1BKN/8GVxVvab25q2aqmiAfVhOIvEMv3HhZjLdspuM$KDX+zPs0av1yDblhiM6X5+M2VVrpejbS2rtFc+tlB1eFpLXxLIFiJa+URd9tcyXUY/kQ/PvKPmcVVNiEXnuyaA" },
    Stored{ scheme: "argon2i", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$argon2i$v=19$m=37,t=2,p=1$uL0FDLAm+I6FGGY$8UmnUQ" },
    Stored{ scheme: "argon2i", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$argon2i$v=19$m=64,t=1,p=1$GTHfH3FDe0GnuC30sSffCw$Lkn3Dvtg3UO+SrrOZSn5O0jIHfkkEHWiQAtrxJCbVjdn" },
    Stored{ scheme: "argon2d", password: "", encoded: "$argon2d$v=19$m=8,t=1,p=1$tY7mgpsxyvG7Zw9Yuksr8g$S3TloY9HNQ1u4ZzItlyKA1IkdOnAO9j9TWwHYfsL5Ww" },
    Stored{ scheme: "argon2d", password: "7077", encoded: "$argon2d$v=19$m=64,t=2,p=2$6o0j5sIEhQY8nabzP9FrWQ$hanPSKZt9fT6TkI2QPIH1XIuV9wD20EVwzaFXyFW12g" },
    Stored{ scheme: "argon2d", password: "70c3a4737377c3b6726420e29883", encoded: "$argon2d$v=19$m=100,t=3,p=3$Tc8CGSPiR5A$urOxsjBrTnCuOry3DnQeaw" },
    Stored{ scheme: "argon2d", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$argon2d$v=19$m=256,t=1,p=4$D9zAVxeHdiRFYQexpiO2ydbgbeIvs9np5k0fHK/g1yg$TchSnuA2ntAOZfkjD5LXSwdbsJ7++rA2M/XCF642vub/2xNEswwrn+p9dbyONnKBPiMlh7hqbrZzIlVHutwshg" },
    Stored{ scheme: "argon2d", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$argon2d$v=19$m=37,t=2,p=1$xilN11amJAO1L/E$abmSnQ" },
    Stored{ scheme: "argon2d", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$argon2d$v=19$m=64,t=1,p=1$su2FXHFuj+BlDUo+ooS9LQ$GeJxkk4mdl4IIUb2KNDqsJKEK/vQWlsGSOENUnQ0RpP2" },
    Stored{ scheme: "scrypt", password: "", encoded: "$scrypt$ln=1,r=1,p=1$wShh9MSSztq/W7ex2zlg3Q$IuwKF3MRf7v4Tf0zoeBGt2yp3BoS5vO68EwtQdi6Oho" },
    Stored{ scheme: "scrypt", password: "7077", encoded: "$scrypt$ln=4,r=8,p=1$oRczmqvxG28kmLoAs6K7sw$/9UYoMwaoSw0Kb/BWrxOAVq5dZKDvgGvJHmdjUKB0VI" },
    Stored{ scheme: "scrypt", password: "70c3a4737377c3b6726420e29883", encoded: "$scrypt$ln=6,r=2,p=3$wSm/6TAarqQ$fl3Nc+XEgqBE/RpyihdSJL/UhrrHUK5r2mcRA+VqvDc" },
    Stored{ scheme: "scrypt", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$scrypt$ln=10,r=8,p=1$+T9u7zlFQVu5W1pm5z5ZoM3Bx9qNLQ$F8c/oi/o8bo/AWXtsGH2on9mHhCgf/q5Y5M2gEYedNk" },
    Stored{ scheme: "scrypt", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$scrypt$ln=4,r=1,p=1$$M3CY550f5gbxqNKhGZEqzHr1yWln4C79jYd89bBBdW4" },
    Stored{ scheme: "scrypt", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$scrypt$ln=5,r=3,p=2$xMtaAnrWAPkR+XNQIwLzvw$ePUpJWuyS5e0w1K8Dc18gUSHpl6ngsk4n6/X8EGt8HbDuN5hLbgk3NygmH1SulUj4vCOEtsdB191pvDmFGNG3w" },
    Stored{ scheme: "bcrypt", password: "", encoded: "$2b$04$.m85mioIUQkBAe8v07xife5jGb0kEUnsohi4KxfRi7ojfFKEEAewK" },
    Stored{ scheme: "bcrypt", password: "7077", encoded: "$2a$04$MgDLsBUugZwfNACLyUOb/.XiHOxMn4K2I39YxL8tHEabMRoEIKnaa" },
    Stored{ scheme: "bcrypt", password: "70c3a4737377c3b6726420e29883", encoded: "$2y$05$rxFng1gi8FyzUn5A/Ekveu7u02mxr6zCqAsCa0qjUcfX/xotHHgxu" },
    Stored{ scheme: "bcrypt", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$2b$06$XNhd.ZS93sXt2tirEcCS2um2tbqahVWK.xG3v/aX7cV2Vj5bmhVqW" },
    Stored{ scheme: "bcrypt", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb4", encoded: "$2b$04$UGqJYF2kedPwSRUB7BewZOnFJN2aSwvrzc7wMmbSbIzP4Ps2mX2vS" },
    Stored{ scheme: "bcrypt", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$2a$05$ZAVaQsWc7M5qb9UWN3v1lu8eUOUDT18QQfmVyqEjFhPEvMSKVs5FG" },
    Stored{ scheme: "pbkdf2-sha256", password: "", encoded: "$pbkdf2-sha256$1$wn1sPRdXdD.exI62AFTnAQ$HXpe1MVEBhfI6JAjeRgLXN4iVlx89GjMUyabJ8eWBHI" },
    Stored{ scheme: "pbkdf2-sha256", password: "7077", encoded: "$pbkdf2-sha256$2$$dRct8jpWmg7CVjwjzHXQWsWFnrk9gevkomrwnyXA6W4" },
    Stored{ scheme: "pbkdf2-sha256", password: "70c3a4737377c3b6726420e29883", encoded: "$pbkdf2-sha256$29$YBKPs9e/VT7xmhRqKQko8A$FPosyPS5b1tElP.SgUs8VT1qNcF.bZDempaUJCItAgA" },
    Stored{ scheme: "pbkdf2-sha256", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$pbkdf2-sha256$1000$tX3dxiQ$rBR0BphdinmVXnsSZXQMC/0ccTStDSkcKUzFfvtxvNg" },
    Stored{ scheme: "pbkdf2-sha256", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$pbkdf2-sha256$3$URUDg5xsVCMclXEzvcoPu2VvNLn9WfZk8U4B1o.wcKsB$kPX5oAGbQGzKOXh6RyaXj0TVyjBANaRu8F1j.zN.sk8" },
    Stored{ scheme: "pbkdf2-sha256", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$pbkdf2-sha256$7$a9dO1JGG.kRGYru34.foKA$FDFM5NFscuT7GaIrCz842M7XZ2asaCcQFmThmKTFjCU" },
    Stored{ scheme: "pbkdf2-sha512", password: "", encoded: "$pbkdf2-sha512$1$bSPjZ8m/H3JVcaxSvl3UKg$V6i0DN96JU/hax5l1TkCkhvQnp/ajEVJasN1Ajv3J58wa10otNLRUeTHyaF6vasCJ13PH43DirhaHNF26.xQwQ" },
    Stored{ scheme: "pbkdf2-sha512", password: "7077", encoded: "$pbkdf2-sha512$2$$Uf.jBDpv9Y03yS6frXiZAS6QTYjWSAAkbbRErVxF1svEfpKjlvRb01o2veRXalS2tUx1CfwqdfXMNT6D0fgXqA" },
    Stored{ scheme: "pbkdf2-sha512", password: "70c3a4737377c3b6726420e29883", encoded: "$pbkdf2-sha512$29$REqQfsesx9JH7rImtHfY9A$3Kl7JFXKoWja3n4cAv4FR38iRdvHlDZSbj59JJKTBquas/KpFkvc9t3DXcIsG64yOO.mNN/RGND6axLFsPW6wA" },
    Stored{ scheme: "pbkdf2-sha512", password: "048cfdc86f58fe10f0c49432a75765d5a2a7c2d7656dbfaa4a625ef8fe6d1ed6781f7ffd2c9857dc712ffa7b4199a480d350a1c9b98b126c85fa60211113ba53fbbe1f5bf087dab6", encoded: "$pbkdf2-sha512$1000$PFBzsnA$CX3gqcSilAPyOQF03aTlyIAQ.7UQphqUFd8P6/bLSSw9EiKqAxBAhhaF3bG0TjbSZgKGPHiTBv11KACkwykmSg" },
    Stored{ scheme: "pbkdf2-sha512", password: "66bc3c3970821f0ac31db2993e48a766ddc21728cffd8eb3758a53cfd424937a0d8d2461f38e1f87decf776e295c493c290b9b9e7713ae78ce8d3b9becb5160935163190f3fbebb48cda2137f78d7fc34f84ec70545726322451e7749be9175d0538f18c", encoded: "$pbkdf2-sha512$3$fi/97FSk9GJj7GIv2j..21lwIiiitsSarSyLj/jPzVwh$di1H3022hrL2.Uos8wkBUu3h/M25EEfijSNey5B4YqXhpmetVpct2h.Gck5cVgellqRfSGJJ96v0jlz4dtfd5w" },
    Stored{ scheme: "pbkdf2-sha512", password: "636f727265637420686f727365206261747465727920737461706c65", encoded: "$pbkdf2-sha512$7$C1YFMQ04egxkFH/8s82cUg$c9z8ssvaUdTncSSzP43F6AXUmJQ3q1sjSc9pQ7RpVs2sVa8EmZEKpDcWii9sPyMGlcFVffTZVogXD//xP7BaAA" },
]
