package org.deox.greet

import android.app.Activity
import android.os.Bundle
import android.text.Editable
import android.text.TextWatcher
import android.view.Gravity
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView

// A name typed in, and what the library makes of it.
class MainActivity : Activity() {
    lateinit var greeting: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val name = EditText(this).apply { hint = "Your name" }
        greeting = TextView(this).apply {
            textSize = 24f
            text = Greet.hello("")
        }
        val sum = TextView(this).apply { text = "0 + 1 + ... + 99 = ${Greet.sum(100)}" }
        name.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) {
                greeting.text = Greet.hello(s.toString())
            }
        })
        setContentView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
            addView(name)
            addView(greeting)
            addView(sum)
        })
    }
}
