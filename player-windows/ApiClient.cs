using System;
using System.Net.Http;
using System.Text;
using System.Threading.Tasks;
using Newtonsoft.Json;

namespace PemanggilanPlayer
{
    public sealed class ApiClient : IDisposable
    {
        private readonly HttpClient _http;
        private readonly string _baseUrl;
        private readonly JsonSerializerSettings _jsonSettings = new JsonSerializerSettings
        {
            DateParseHandling = DateParseHandling.None,
        };

        public ApiClient(string baseUrl, string apiKey, int timeoutMs = 10000)
        {
            _baseUrl = (baseUrl ?? "http://localhost:8050").TrimEnd('/');
            _http = new HttpClient { Timeout = TimeSpan.FromMilliseconds(timeoutMs) };
            if (!string.IsNullOrWhiteSpace(apiKey))
            {
                _http.DefaultRequestHeaders.Add("X-API-Key", apiKey);
            }
            _http.DefaultRequestHeaders.TryAddWithoutValidation("User-Agent", "PanggilanPlayer-CSharp");
        }

        private async Task<T> GetAsync<T>(string path)
        {
            using (HttpResponseMessage response = await _http.GetAsync(_baseUrl + path))
            {
                string text = await response.Content.ReadAsStringAsync();
                if (!response.IsSuccessStatusCode)
                {
                    throw new HttpRequestException("GET " + path + " HTTP " + (int)response.StatusCode + ": " + Shorten(text));
                }
                return JsonConvert.DeserializeObject<T>(text, _jsonSettings);
            }
        }

        private async Task PostAsync(string path, object payload)
        {
            string json = JsonConvert.SerializeObject(payload);
            using (StringContent content = new StringContent(json, Encoding.UTF8, "application/json"))
            using (HttpResponseMessage response = await _http.PostAsync(_baseUrl + path, content))
            {
                string text = await response.Content.ReadAsStringAsync();
                if (!response.IsSuccessStatusCode)
                {
                    throw new HttpRequestException("POST " + path + " HTTP " + (int)response.StatusCode + ": " + Shorten(text));
                }
            }
        }

        private static string Shorten(string text)
        {
            if (string.IsNullOrEmpty(text)) return "";
            return text.Length > 200 ? text.Substring(0, 200) : text;
        }

        public Task<MetaResponse> GetMetaAsync()
        {
            return GetAsync<MetaResponse>("/api/meta");
        }

        public Task<VehiclesResponse> GetVehiclesAsync()
        {
            return GetAsync<VehiclesResponse>("/api/vehicles");
        }

        public Task<CommandsResponse> GetPendingCommandsAsync()
        {
            return GetAsync<CommandsResponse>("/api/commands?pending=1");
        }

        public Task RegisterDeviceAsync(string id, string name)
        {
            return PostAsync("/api/devices/register", new { id = id, name = name });
        }

        public Task VehiclePlayedAsync(string id, bool success, string error)
        {
            return PostAsync("/api/vehicles/" + Uri.EscapeDataString(id) + "/played", new
            {
                success = success,
                error = success ? null : error,
            });
        }

        public Task CommandDoneAsync(string id, bool success, string error)
        {
            return PostAsync("/api/commands/" + Uri.EscapeDataString(id) + "/done", new
            {
                success = success,
                error = success ? null : error,
            });
        }

        public void Dispose()
        {
            _http.Dispose();
        }
    }
}
