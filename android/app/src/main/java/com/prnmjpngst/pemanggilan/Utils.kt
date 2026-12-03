package com.prnmjpngst.pemanggilan

fun buildClips(plate: String, gagal: Boolean): List<Any> {
    val plateChars = plate.uppercase().filter { it.isLetterOrDigit() }.toList()
    val plateClips = plateChars.mapNotNull { ch ->
        when {
            ch.isDigit() -> "$ch.mp3"
            ch in 'A'..'Z' -> "${ch.lowercaseChar()}.mp3"
            else -> null
        }
    }
    val tujuan = if (gagal) "ruang-penguji.mp3" else "loket-pengambilan.mp3"
    val clips = mutableListOf<Any>("panggilan.mp3")

    fun addPlateWithDelays(clips: MutableList<Any>, clipsList: List<String>, chars: List<Char>) {
        clipsList.forEachIndexed { idx, clip ->
            clips.add(clip)
            if (idx < clipsList.lastIndex) {
                val current = chars[idx]
                val next = chars[idx + 1]
                val delay = when {
                    current.isLetter() && next.isDigit() -> 160L   // Letter → Digit
                    current.isDigit() && next.isDigit() -> 80L     // Digit → Digit
                    current.isDigit() && next.isLetter() -> 160L   // Digit → Letter
                    current.isLetter() && next.isLetter() -> 40L   // Letter → Letter
                    else -> 80L
                }
                clips.add(delay)
            }
        }
    }

    addPlateWithDelays(clips, plateClips, plateChars)
    clips.add(tujuan)
    clips.add("saya-ulangi.mp3")
    addPlateWithDelays(clips, plateClips, plateChars)
    clips.add(tujuan)
    return clips
}