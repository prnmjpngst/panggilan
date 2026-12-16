using System;
using System.Linq;
using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Interop;
using Forms = System.Windows.Forms;

namespace PemanggilanPlayer
{
    public static class MonitorHelper
    {
        [DllImport("user32.dll", SetLastError = true)]
        private static extern bool SetWindowPos(
            IntPtr hWnd,
            IntPtr hWndInsertAfter,
            int X,
            int Y,
            int cx,
            int cy,
            uint uFlags);

        private const uint SWP_NOZORDER = 0x0004;
        private const uint SWP_SHOWWINDOW = 0x0040;

        public static Forms.Screen PickScreen(string preference)
        {
            Forms.Screen[] screens = Forms.Screen.AllScreens;
            if (screens == null || screens.Length == 0) return null;

            string pref = (preference ?? "auto").Trim();
            if (string.IsNullOrEmpty(pref) ||
                pref.Equals("auto", StringComparison.OrdinalIgnoreCase) ||
                pref.Equals("secondary", StringComparison.OrdinalIgnoreCase))
            {
                return screens.FirstOrDefault(s => !s.Primary)
                    ?? screens.FirstOrDefault(s => s.Primary)
                    ?? screens[0];
            }

            if (pref.Equals("primary", StringComparison.OrdinalIgnoreCase))
            {
                return screens.FirstOrDefault(s => s.Primary) ?? screens[0];
            }

            int index;
            if (int.TryParse(pref, out index) && index >= 0 && index < screens.Length)
            {
                return screens[index];
            }

            Forms.Screen byName = screens.FirstOrDefault(s =>
                !string.IsNullOrEmpty(s.DeviceName) &&
                s.DeviceName.IndexOf(pref, StringComparison.OrdinalIgnoreCase) >= 0);
            if (byName != null) return byName;

            return screens.FirstOrDefault(s => !s.Primary)
                ?? screens.FirstOrDefault(s => s.Primary)
                ?? screens[0];
        }

        public static Forms.Screen ApplyFullscreen(Window window, string preference)
        {
            Forms.Screen screen = PickScreen(preference);
            if (screen == null) return null;

            IntPtr hwnd = new WindowInteropHelper(window).Handle;
            if (hwnd == IntPtr.Zero) return screen;

            window.WindowState = WindowState.Normal;
            var bounds = screen.Bounds;
            SetWindowPos(hwnd, IntPtr.Zero, bounds.Left, bounds.Top, bounds.Width, bounds.Height, SWP_NOZORDER | SWP_SHOWWINDOW);
            window.Topmost = true;
            return screen;
        }

        public static string DescribeScreens()
        {
            return string.Join(" | ", Forms.Screen.AllScreens.Select(s =>
                (s.Primary ? "primary:" : "secondary:") + s.DeviceName + " " + s.Bounds.Width + "x" + s.Bounds.Height + "@" + s.Bounds.Left + "," + s.Bounds.Top));
        }
    }
}
