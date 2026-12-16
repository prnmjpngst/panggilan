using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using Newtonsoft.Json;

namespace PemanggilanPlayer
{
    public sealed class PlayerConfig
    {
        public string BaseUrl { get; set; } = "http://localhost:8050";
        public string ApiKey { get; set; } = "panggilan-dev-key-2026-change-me";
        public string DeviceName { get; set; } = "Display TV";
        public string Monitor { get; set; } = "auto";
        public int PollIntervalMs { get; set; } = 1500;
        public int RepeatCount { get; set; } = 2;
        public int RepeatDelayMs { get; set; } = 5000;
        public double ScrollSpeedPxPerSec { get; set; } = 28;
        public int ScrollBottomDwellMs { get; set; } = 5000;
        public double Volume { get; set; } = 1.0;
        public List<string> AudioOutputs { get; set; } = new List<string>();

        public static PlayerConfig Load(string baseDir)
        {
            string path = Environment.GetEnvironmentVariable("PEMANGGILAN_PLAYER_CONFIG");
            if (string.IsNullOrWhiteSpace(path)) path = Path.Combine(baseDir, "player.config.json");

            PlayerConfig cfg = null;
            if (!string.IsNullOrWhiteSpace(path) && File.Exists(path))
            {
                try
                {
                    cfg = JsonConvert.DeserializeObject<PlayerConfig>(File.ReadAllText(path));
                }
                catch
                {
                    cfg = null;
                }
            }
            if (cfg == null) cfg = new PlayerConfig();

            if (string.IsNullOrWhiteSpace(cfg.BaseUrl)) cfg.BaseUrl = "http://localhost:8050";
            cfg.BaseUrl = cfg.BaseUrl.Trim().TrimEnd('/');
            if (string.IsNullOrWhiteSpace(cfg.DeviceName)) cfg.DeviceName = "Display TV";
            if (string.IsNullOrWhiteSpace(cfg.Monitor)) cfg.Monitor = "auto";
            if (cfg.PollIntervalMs < 300) cfg.PollIntervalMs = 300;
            if (cfg.RepeatCount < 1) cfg.RepeatCount = 1;
            if (cfg.RepeatDelayMs < 0) cfg.RepeatDelayMs = 0;
            if (cfg.ScrollSpeedPxPerSec <= 0) cfg.ScrollSpeedPxPerSec = 28;
            if (cfg.ScrollBottomDwellMs < 0) cfg.ScrollBottomDwellMs = 0;
            if (cfg.Volume < 0) cfg.Volume = 0;
            if (cfg.Volume > 1) cfg.Volume = 1;
            if (cfg.AudioOutputs == null) cfg.AudioOutputs = new List<string>();
            cfg.AudioOutputs = cfg.AudioOutputs
                .Where(n => !string.IsNullOrWhiteSpace(n))
                .Select(n => n.Trim())
                .ToList();
            return cfg;
        }
    }

    public sealed class PlayerState
    {
        public string DeviceId { get; set; } = "";
        public List<string> ProcessedPlays { get; set; } = new List<string>();
        public List<string> ProcessedCommands { get; set; } = new List<string>();
    }

    public static class StateStore
    {
        public static string DataDir
        {
            get
            {
                string root = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
                if (string.IsNullOrWhiteSpace(root)) root = AppDomain.CurrentDomain.BaseDirectory;
                string dir = Path.Combine(root, "PemanggilanPlayer");
                Directory.CreateDirectory(dir);
                return dir;
            }
        }

        public static PlayerState Load()
        {
            string path = Path.Combine(DataDir, "state.json");
            try
            {
                if (File.Exists(path))
                {
                    PlayerState state = JsonConvert.DeserializeObject<PlayerState>(File.ReadAllText(path));
                    if (state != null)
                    {
                        if (state.ProcessedPlays == null) state.ProcessedPlays = new List<string>();
                        if (state.ProcessedCommands == null) state.ProcessedCommands = new List<string>();
                        return state;
                    }
                }
            }
            catch { }
            return new PlayerState();
        }

        public static void Save(PlayerState state)
        {
            try
            {
                string path = Path.Combine(DataDir, "state.json");
                string tmp = path + ".tmp";
                File.WriteAllText(tmp, JsonConvert.SerializeObject(state, Formatting.Indented));
                if (File.Exists(path)) File.Delete(path);
                File.Move(tmp, path);
            }
            catch { }
        }

        public static void AppendLog(string message)
        {
            try
            {
                string path = Path.Combine(DataDir, "player.log");
                FileInfo info = new FileInfo(path);
                if (info.Exists && info.Length > 1024 * 1024) File.Delete(path);
                File.AppendAllText(path, DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss") + " " + message + Environment.NewLine);
            }
            catch { }
        }
    }
}
