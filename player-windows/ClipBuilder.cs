using System;
using System.Collections.Generic;
using System.Linq;

namespace PemanggilanPlayer
{
    public static class ClipBuilder
    {
        public static string DestinationForResult(string result)
        {
            string normalized = (result ?? "").Trim().ToUpperInvariant();
            return normalized == "LULUS" ? "LOKET PENGAMBILAN" : "RUANG PENGUJI";
        }

        public static List<object> BuildClips(string plate, bool gagal)
        {
            string upper = (plate ?? "").ToUpperInvariant();
            List<char> chars = upper.Where(ch => (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')).ToList();
            List<string> plateClips = chars
                .Select(ch => (ch >= '0' && ch <= '9') ? ch + ".mp3" : char.ToLowerInvariant(ch) + ".mp3")
                .ToList();
            string tujuan = gagal ? "ruang-penguji.mp3" : "loket-pengambilan.mp3";

            List<object> clips = new List<object>();
            clips.Add("panggilan.mp3");
            AddPlateWithDelays(clips, plateClips, chars);
            clips.Add(tujuan);
            clips.Add("saya-ulangi.mp3");
            AddPlateWithDelays(clips, plateClips, chars);
            clips.Add(tujuan);
            return clips;
        }

        private static void AddPlateWithDelays(List<object> clips, List<string> plateClips, List<char> chars)
        {
            for (int idx = 0; idx < plateClips.Count; idx++)
            {
                clips.Add(plateClips[idx]);
                if (idx >= plateClips.Count - 1) continue;

                char current = chars[idx];
                char next = chars[idx + 1];
                bool currentLetter = current >= 'A' && current <= 'Z';
                bool nextLetter = next >= 'A' && next <= 'Z';
                bool currentDigit = current >= '0' && current <= '9';
                bool nextDigit = next >= '0' && next <= '9';

                int delay;
                if (currentLetter && nextDigit) delay = 160;
                else if (currentDigit && nextDigit) delay = 80;
                else if (currentDigit && nextLetter) delay = 160;
                else if (currentLetter && nextLetter) delay = 40;
                else delay = 80;
                clips.Add(delay);
            }
        }
    }
}
