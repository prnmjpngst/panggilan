using System;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Media;

namespace PemanggilanPlayer
{
    public sealed class AudioPlayer : IDisposable
    {
        private readonly MediaPlayer _player = new MediaPlayer();
        private double _volume = 1.0;

        public double Volume
        {
            get { return _volume; }
            set
            {
                _volume = Math.Max(0, Math.Min(1, value));
                try { _player.Volume = _volume; } catch { }
            }
        }

        public async Task<bool> PlayAsync(Uri source, CancellationToken ct)
        {
            if (ct.IsCancellationRequested) return false;

            TaskCompletionSource<bool> opened = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            TaskCompletionSource<bool> ended = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);

            EventHandler onOpened = null;
            EventHandler onEnded = null;
            EventHandler<ExceptionEventArgs> onFailed = null;
            onOpened = (s, e) => opened.TrySetResult(true);
            onEnded = (s, e) => ended.TrySetResult(true);
            onFailed = (s, e) =>
            {
                opened.TrySetResult(false);
                ended.TrySetResult(false);
            };

            _player.MediaOpened += onOpened;
            _player.MediaEnded += onEnded;
            _player.MediaFailed += onFailed;

            try
            {
                try { _player.Stop(); _player.Close(); } catch { }
                _player.Volume = _volume;
                _player.Open(source);

                using (ct.Register(() =>
                {
                    opened.TrySetCanceled();
                    ended.TrySetCanceled();
                    try { _player.Stop(); } catch { }
                }))
                {
                    if (!await WaitAsync(opened.Task, 15000)) return false;
                    _player.Play();

                    int timeoutMs = 300000;
                    if (_player.NaturalDuration.HasTimeSpan)
                    {
                        double durationMs = _player.NaturalDuration.TimeSpan.TotalMilliseconds;
                        timeoutMs = (int)Math.Min(int.MaxValue, Math.Ceiling(durationMs) + 5000);
                    }

                    if (!await WaitAsync(ended.Task, timeoutMs))
                    {
                        try { _player.Stop(); } catch { }
                        return false;
                    }
                    return true;
                }
            }
            catch
            {
                return false;
            }
            finally
            {
                _player.MediaOpened -= onOpened;
                _player.MediaEnded -= onEnded;
                _player.MediaFailed -= onFailed;
            }
        }

        private static async Task<bool> WaitAsync(Task<bool> task, int timeoutMs)
        {
            Task completed = await Task.WhenAny(task, Task.Delay(Math.Max(1000, timeoutMs)));
            if (completed != task) return false;
            return await task;
        }

        public void Stop()
        {
            try
            {
                _player.Stop();
                _player.Close();
            }
            catch { }
        }

        public void Dispose()
        {
            Stop();
        }
    }
}
