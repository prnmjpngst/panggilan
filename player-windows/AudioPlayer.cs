using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using NAudio.CoreAudioApi;
using NAudio.Wave;

namespace PemanggilanPlayer
{
    public sealed class AudioPlayer : IDisposable
    {
        private readonly double _volume;
        private readonly string[] _configuredOutputs;
        private readonly MMDeviceEnumerator _enumerator = new MMDeviceEnumerator();

        public AudioPlayer(double volume, IEnumerable<string> configuredOutputs)
        {
            _volume = Math.Max(0, Math.Min(1, volume));
            _configuredOutputs = (configuredOutputs ?? Enumerable.Empty<string>())
                .Where(n => !string.IsNullOrWhiteSpace(n))
                .Select(n => n.Trim())
                .ToArray();
        }

        public string DescribeOutputs()
        {
            try
            {
                List<string> names = new List<string>();
                IEnumerable<MMDevice> devices = _enumerator.EnumerateAudioEndPoints(DataFlow.Render, DeviceState.Active);
                foreach (MMDevice device in devices)
                {
                    try { names.Add(device.FriendlyName); } finally { device.Dispose(); }
                }
                string configured = _configuredOutputs.Length == 0
                    ? "(default Windows output)"
                    : string.Join(" | ", _configuredOutputs);
                return "available=[" + string.Join(" | ", names) + "] configured=" + configured;
            }
            catch (Exception ex)
            {
                return "enumerate error: " + ex.Message;
            }
        }

        private List<MMDevice> ResolveOutputs()
        {
            List<MMDevice> all = _enumerator
                .EnumerateAudioEndPoints(DataFlow.Render, DeviceState.Active)
                .ToList();

            if (_configuredOutputs.Length == 0)
            {
                foreach (MMDevice d in all) d.Dispose();
                return new List<MMDevice>
                {
                    _enumerator.GetDefaultAudioEndpoint(DataFlow.Render, Role.Multimedia),
                };
            }

            List<MMDevice> selected = new List<MMDevice>();
            foreach (string wanted in _configuredOutputs)
            {
                MMDevice match = all.FirstOrDefault(d =>
                    string.Equals(d.FriendlyName, wanted, StringComparison.OrdinalIgnoreCase));
                if (match == null)
                {
                    match = all.FirstOrDefault(d =>
                        d.FriendlyName.IndexOf(wanted, StringComparison.OrdinalIgnoreCase) >= 0);
                }
                if (match == null)
                {
                    StateStore.AppendLog("audio output tidak ditemukan: " + wanted);
                    continue;
                }
                if (!selected.Any(s => string.Equals(s.ID, match.ID, StringComparison.Ordinal)))
                {
                    selected.Add(match);
                }
            }

            foreach (MMDevice d in all)
            {
                if (!selected.Any(s => string.Equals(s.ID, d.ID, StringComparison.Ordinal))) d.Dispose();
            }

            if (selected.Count == 0)
            {
                selected.Add(_enumerator.GetDefaultAudioEndpoint(DataFlow.Render, Role.Multimedia));
            }
            return selected;
        }

        public async Task<bool> PlayAsync(string filePath, CancellationToken ct)
        {
            if (ct.IsCancellationRequested) return false;
            if (string.IsNullOrWhiteSpace(filePath) || !File.Exists(filePath))
            {
                StateStore.AppendLog("audio file tidak ditemukan: " + filePath);
                return false;
            }

            List<MMDevice> devices = null;
            try
            {
                devices = ResolveOutputs();
                Task<bool>[] tasks = devices.Select(d => PlayOnDeviceAsync(filePath, d, ct)).ToArray();
                bool[] results = await Task.WhenAll(tasks);
                return results.All(r => r);
            }
            catch (Exception ex)
            {
                StateStore.AppendLog("audio error: " + ex.Message);
                return false;
            }
            finally
            {
                if (devices != null)
                {
                    foreach (MMDevice d in devices)
                    {
                        try { d.Dispose(); } catch { }
                    }
                }
            }
        }

        private async Task<bool> PlayOnDeviceAsync(string filePath, MMDevice device, CancellationToken ct)
        {
            try
            {
                using (AudioFileReader reader = new AudioFileReader(filePath))
                using (WasapiOut output = new WasapiOut(device, AudioClientShareMode.Shared, true, 120))
                {
                    reader.Volume = (float)_volume;
                    TaskCompletionSource<bool> stopped = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
                    output.PlaybackStopped += (s, e) => stopped.TrySetResult(e.Exception == null);
                    output.Init(reader);
                    output.Play();

                    using (ct.Register(() =>
                    {
                        stopped.TrySetCanceled();
                        try { output.Stop(); } catch { }
                    }))
                    {
                        Task completed = await Task.WhenAny(stopped.Task, Task.Delay(600000));
                        if (completed != stopped.Task)
                        {
                            try { output.Stop(); } catch { }
                            return false;
                        }
                        return await stopped.Task;
                    }
                }
            }
            catch (Exception ex)
            {
                StateStore.AppendLog("audio error (" + device.FriendlyName + "): " + ex.Message);
                return false;
            }
        }

        public void Dispose()
        {
            try { _enumerator.Dispose(); } catch { }
        }
    }
}
