using System;
using System.Collections.Generic;
using System.Globalization;
using Newtonsoft.Json;

namespace PemanggilanPlayer
{
    public sealed class SyncInfo
    {
        [JsonProperty("configured")] public bool Configured { get; set; }
        [JsonProperty("source")] public string Source { get; set; }
        [JsonProperty("lastAttemptAt")] public string LastAttemptAt { get; set; }
        [JsonProperty("lastSuccessAt")] public string LastSuccessAt { get; set; }
        [JsonProperty("lastError")] public string LastError { get; set; }
        [JsonProperty("intervalMs")] public long IntervalMs { get; set; }
    }

    public sealed class MetaResponse
    {
        [JsonProperty("headers")] public List<string> Headers { get; set; }
        [JsonProperty("count")] public int Count { get; set; }
        [JsonProperty("lastSync")] public string LastSync { get; set; }
        [JsonProperty("paused")] public bool Paused { get; set; }
        [JsonProperty("sync")] public SyncInfo Sync { get; set; }
    }

    public sealed class VehiclesResponse
    {
        [JsonProperty("headers")] public List<string> Headers { get; set; }
        [JsonProperty("lastSync")] public string LastSync { get; set; }
        [JsonProperty("items")] public List<Vehicle> Items { get; set; }
    }

    public sealed class Vehicle
    {
        [JsonProperty("id")] public string Id { get; set; }
        [JsonProperty("raw")] public Dictionary<string, object> Raw { get; set; }
        [JsonProperty("status")] public string Status { get; set; }
        [JsonProperty("calledCount")] public int CalledCount { get; set; }
        [JsonProperty("lastCalledAt")] public string LastCalledAt { get; set; }
        [JsonProperty("doneAt")] public string DoneAt { get; set; }
        [JsonProperty("playRequestedAt")] public string PlayRequestedAt { get; set; }
        [JsonProperty("playedAt")] public string PlayedAt { get; set; }
        [JsonProperty("playTargetDevice")] public string PlayTargetDevice { get; set; }
        [JsonProperty("playRequestId")] public string PlayRequestId { get; set; }
        [JsonProperty("playResult")] public string PlayResult { get; set; }
        [JsonProperty("playError")] public string PlayError { get; set; }
        [JsonProperty("visibleAfter")] public string VisibleAfter { get; set; }

        private string RawValue(string key)
        {
            if (Raw == null || string.IsNullOrEmpty(key)) return "";
            object value;
            if (!Raw.TryGetValue(key, out value) || value == null) return "";
            return (Convert.ToString(value, CultureInfo.InvariantCulture) ?? "").Trim();
        }

        public string NomorUji
        {
            get
            {
                string value = RawValue("NOMOR UJI");
                return string.IsNullOrWhiteSpace(value) ? (Id ?? "") : value;
            }
        }
        public string Plate { get { return RawValue("NOMOR KENDARAAN"); } }
        public string Jenis { get { return RawValue("JENIS KENDARAAN"); } }
        public string Result { get { return RawValue("HASIL UJI"); } }
    }

    public sealed class Command
    {
        [JsonProperty("id")] public string Id { get; set; }
        [JsonProperty("type")] public string Type { get; set; }
        [JsonProperty("plate")] public string Plate { get; set; }
        [JsonProperty("gagal")] public bool Gagal { get; set; }
        [JsonProperty("targetDevice")] public string TargetDevice { get; set; }
        [JsonProperty("createdAt")] public string CreatedAt { get; set; }
        [JsonProperty("doneAt")] public string DoneAt { get; set; }
    }

    public sealed class CommandsResponse
    {
        [JsonProperty("commands")] public List<Command> Commands { get; set; }
    }
}
