import SwiftUI

// A name typed in, and what the library makes of it.
struct ContentView: View {
    @State private var name = ""

    var body: some View {
        VStack(spacing: 16) {
            TextField("Your name", text: $name)
                .textFieldStyle(.roundedBorder)
                .accessibilityIdentifier("name")
            Text(Greet.hello(name))
                .font(.title)
                .accessibilityIdentifier("greeting")
            Text("0 + 1 + ... + 99 = \(Greet.sum(100))")
                .foregroundStyle(.secondary)
        }
        .padding()
    }
}
