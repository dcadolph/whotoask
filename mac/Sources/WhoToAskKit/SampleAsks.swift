import Foundation

// SampleAsks are the example questions Home and Search offer while the sample company is loaded.
public enum SampleAsks {
    // questions are the examples in the order shown. The first is a full sentence, so a person
    // sees that a problem can be typed in their own words.
    public static let questions = [
        "billing keeps breaking for some customers", "kafka is falling behind again", "terraform",
    ]
    // intro stands over the examples on Home.
    public static let intro = "You're looking at the sample company. Try a question."
    // label stands before the examples.
    public static let label = "Try asking"

    // spoken is what VoiceOver reads for the button that asks question.
    public static func spoken(_ question: String) -> String { "Search for \(question)" }
}
