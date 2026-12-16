using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;

namespace PemanggilanPlayer
{
    public partial class MainWindow : Window
    {
        private const double RowHeight = 178;
        private static readonly double[] ColumnWidths = new double[] { 80, 520, 740, 442 };

        private static readonly FontFamily UiFont = new FontFamily("Segoe UI");
        private static readonly SolidColorBrush MutedBrush = BrushOf("#9FC0DD");
        private static readonly SolidColorBrush WhiteBrush = BrushOf("#FFFFFF");
        private static readonly SolidColorBrush RowAltBrush = BrushOf("#0A203A");
        private static readonly SolidColorBrush RowLineBrush = MakeBrush(Color.FromArgb(36, 159, 192, 221));

        private static readonly SolidColorBrush BadgePanggilBg = MakeBrush(Color.FromArgb(56, 224, 75, 75));
        private static readonly SolidColorBrush BadgePanggilBorder = MakeBrush(Color.FromArgb(166, 224, 75, 75));
        private static readonly SolidColorBrush BadgePanggilFg = MakeBrush(Color.FromRgb(255, 185, 185));
        private static readonly SolidColorBrush BadgeLulusBg = MakeBrush(Color.FromArgb(56, 61, 174, 106));
        private static readonly SolidColorBrush BadgeLulusBorder = MakeBrush(Color.FromArgb(166, 61, 174, 106));
        private static readonly SolidColorBrush BadgeLulusFg = MakeBrush(Color.FromRgb(189, 242, 209));
        private static readonly SolidColorBrush BadgePerbaikanBg = MakeBrush(Color.FromArgb(56, 245, 166, 35));
        private static readonly SolidColorBrush BadgePerbaikanBorder = MakeBrush(Color.FromArgb(166, 245, 166, 35));
        private static readonly SolidColorBrush BadgePerbaikanFg = MakeBrush(Color.FromRgb(255, 226, 168));
        private static readonly SolidColorBrush BadgeLainBg = MakeBrush(Color.FromArgb(30, 159, 192, 221));
        private static readonly SolidColorBrush BadgeLainBorder = MakeBrush(Color.FromArgb(90, 159, 192, 221));
        private static readonly SolidColorBrush BadgeLainFg = MakeBrush(Color.FromRgb(201, 220, 240));

        private readonly PlayerConfig _config;
        private readonly ApiClient _api;
        private readonly AudioPlayer _audio;
        private readonly PlayerState _state;
        private readonly string _deviceId;
        private readonly HashSet<string> _processedPlays = new HashSet<string>();
        private readonly HashSet<string> _processedCommands = new HashSet<string>();
        private readonly DispatcherTimer _scrollTimer;
        private readonly CancellationTokenSource _cts = new CancellationTokenSource();

        private bool _playing;
        private bool _overlayActive;
        private double _scrollOffset;
        private double _scrollMax;
        private double _scrollDirection = 1;
        private DateTime _lastScrollTick = DateTime.UtcNow;
        private DateTime _scrollDwellUntil = DateTime.MinValue;
        private DateTime _lastDeviceRegister = DateTime.MinValue;
        private string _lastTableSignature = "";

        public MainWindow()
        {
            _config = PlayerConfig.Load(AppDomain.CurrentDomain.BaseDirectory);
            InitializeComponent();
            LoadLogo(LogoLeft, "pemkab-lumajang.png");
            LoadLogo(LogoRight, "kemenhub-dishub.png");
            _api = new ApiClient(_config.BaseUrl, _config.ApiKey);
            _audio = new AudioPlayer(_config.Volume, _config.AudioOutputs);
            _state = StateStore.Load();
            if (string.IsNullOrWhiteSpace(_state.DeviceId))
            {
                _state.DeviceId = "display-" + Guid.NewGuid().ToString("N").Substring(0, 8);
                StateStore.Save(_state);
            }
            _deviceId = _state.DeviceId;
            foreach (string id in _state.ProcessedPlays)
            {
                if (!string.IsNullOrWhiteSpace(id)) _processedPlays.Add(id);
            }
            foreach (string id in _state.ProcessedCommands)
            {
                if (!string.IsNullOrWhiteSpace(id)) _processedCommands.Add(id);
            }

            _scrollTimer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(16) };
            _scrollTimer.Tick += ScrollTimer_Tick;

            SourceInitialized += (s, e) =>
            {
                try { MonitorHelper.ApplyFullscreen(this, _config.Monitor); }
                catch (Exception ex) { Log("monitor error: " + ex.Message); }
            };
        }

        private static void LoadLogo(Image image, string fileName)
        {
            try
            {
                string path = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "branding", fileName);
                if (File.Exists(path))
                {
                    BitmapImage bitmap = new BitmapImage();
                    bitmap.BeginInit();
                    bitmap.CacheOption = BitmapCacheOption.OnLoad;
                    bitmap.UriSource = new Uri(Path.GetFullPath(path), UriKind.Absolute);
                    bitmap.EndInit();
                    bitmap.Freeze();
                    image.Source = bitmap;
                }
                else
                {
                    Log("logo tidak ditemukan: " + path);
                }
            }
            catch (Exception ex)
            {
                Log("logo error: " + ex.Message);
            }
        }

        private static SolidColorBrush MakeBrush(Color color)
        {
            SolidColorBrush brush = new SolidColorBrush(color);
            brush.Freeze();
            return brush;
        }

        private static SolidColorBrush BrushOf(string hex)
        {
            return MakeBrush((Color)ColorConverter.ConvertFromString(hex));
        }

        private static void Log(string message)
        {
            StateStore.AppendLog(message);
            System.Diagnostics.Debug.WriteLine(message);
        }

        private void Window_Loaded(object sender, RoutedEventArgs e)
        {
            try
            {
                var screen = MonitorHelper.ApplyFullscreen(this, _config.Monitor);
                Log("screens: " + MonitorHelper.DescribeScreens() + " -> selected: " + (screen != null ? screen.DeviceName : "none"));
            }
            catch (Exception ex)
            {
                Log("monitor error: " + ex.Message);
            }
            try { Log("audio: " + _audio.DescribeOutputs()); }
            catch (Exception ex) { Log("audio describe error: " + ex.Message); }
            Activate();
            UpdateLayout();
            UpdateScrollBounds();
            _lastScrollTick = DateTime.UtcNow;
            _scrollTimer.Start();
            _ = PollLoopAsync(_cts.Token);
        }

        private void Window_Closing(object sender, System.ComponentModel.CancelEventArgs e)
        {
            _cts.Cancel();
            _scrollTimer.Stop();
            SaveState();
            _audio.Dispose();
            _api.Dispose();
        }

        private void SaveState()
        {
            _state.DeviceId = _deviceId;
            _state.ProcessedPlays = _processedPlays.ToList();
            _state.ProcessedCommands = _processedCommands.ToList();
            StateStore.Save(_state);
        }

        private async Task RegisterDeviceIfNeededAsync()
        {
            if ((DateTime.UtcNow - _lastDeviceRegister).TotalSeconds < 10) return;
            _lastDeviceRegister = DateTime.UtcNow;
            try
            {
                await _api.RegisterDeviceAsync(_deviceId, _config.DeviceName);
            }
            catch (Exception ex)
            {
                Log("register error: " + ex.Message);
            }
        }

        private async Task PollLoopAsync(CancellationToken ct)
        {
            while (!ct.IsCancellationRequested)
            {
                try
                {
                    await RegisterDeviceIfNeededAsync();

                    MetaResponse meta = await _api.GetMetaAsync();
                    VehiclesResponse vehiclesResponse = await _api.GetVehiclesAsync();
                    List<Vehicle> items = new List<Vehicle>();
                    if (vehiclesResponse != null && vehiclesResponse.Items != null)
                    {
                        items = vehiclesResponse.Items
                            .Where(v => !string.Equals((v.Status ?? "").Trim(), "done", StringComparison.OrdinalIgnoreCase))
                            .ToList();
                    }
                    RenderTable(items);

                    bool paused = meta != null && meta.Paused;
                    if (!_playing && !paused)
                    {
                        PlayTask vehicleTask = FindVehiclePlayTask(items);
                        if (vehicleTask != null)
                        {
                            StartPlayTask(vehicleTask);
                        }
                        else
                        {
                            CommandsResponse commandsResponse = await _api.GetPendingCommandsAsync();
                            PlayTask commandTask = FindCommandTask(commandsResponse != null ? commandsResponse.Commands : null);
                            if (commandTask != null) StartPlayTask(commandTask);
                        }
                    }
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    Log("poll error: " + ex.Message);
                }

                try
                {
                    await Task.Delay(_config.PollIntervalMs, ct);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
            }
        }

        private PlayTask FindVehiclePlayTask(List<Vehicle> items)
        {
            foreach (Vehicle v in items)
            {
                if (string.IsNullOrWhiteSpace(v.PlayRequestedAt)) continue;
                if (!string.IsNullOrWhiteSpace(v.PlayTargetDevice) &&
                    !string.Equals(v.PlayTargetDevice, _deviceId, StringComparison.Ordinal)) continue;
                if (!string.IsNullOrWhiteSpace(v.PlayedAt) &&
                    string.CompareOrdinal(v.PlayRequestedAt, v.PlayedAt) <= 0) continue;

                string playId = !string.IsNullOrWhiteSpace(v.PlayRequestId)
                    ? v.PlayRequestId
                    : v.Id + ":" + v.PlayRequestedAt;
                if (_processedPlays.Contains(playId)) continue;

                string result = (v.Result ?? "").Trim();
                bool gagal = !string.Equals(result, "LULUS", StringComparison.OrdinalIgnoreCase);
                return new PlayTask
                {
                    Single = false,
                    Plate = v.Plate,
                    Destination = ClipBuilder.DestinationForResult(result),
                    Clips = ClipBuilder.BuildClips(v.Plate, gagal),
                    Repeats = _config.RepeatCount,
                    Vehicle = v,
                    PlayId = playId,
                };
            }
            return null;
        }

        private PlayTask FindCommandTask(IEnumerable<Command> commands)
        {
            if (commands == null) return null;
            foreach (Command c in commands
                .Where(c => c != null && string.IsNullOrWhiteSpace(c.DoneAt))
                .OrderBy(c => c.CreatedAt ?? "", StringComparer.Ordinal))
            {
                if (!string.IsNullOrWhiteSpace(c.TargetDevice) &&
                    !string.Equals(c.TargetDevice, _deviceId, StringComparison.Ordinal)) continue;
                if (_processedCommands.Contains(c.Id)) continue;

                string type = (c.Type ?? "").Trim().ToLowerInvariant();
                if (type == "mulai-uji")
                {
                    return new PlayTask
                    {
                        Single = true,
                        SingleClip = "mulai-uji.mp3",
                        Kicker = "INFORMASI",
                        Title = "MULAI UJI",
                        Command = c,
                    };
                }
                if (type == "indonesia-raya")
                {
                    return new PlayTask
                    {
                        Single = true,
                        SingleClip = "indonesia-raya.mp3",
                        Kicker = "LAGU KEBANGSAAN",
                        Title = "INDONESIA RAYA",
                        Command = c,
                    };
                }

                string plate = c.Plate ?? "";
                bool gagal = c.Gagal;
                return new PlayTask
                {
                    Single = false,
                    Plate = plate,
                    Destination = gagal ? "RUANG PENGUJI" : "LOKET PENGAMBILAN",
                    Clips = ClipBuilder.BuildClips(plate, gagal),
                    Repeats = 1,
                    Command = c,
                };
            }
            return null;
        }

        private void StartPlayTask(PlayTask task)
        {
            if (_playing) return;
            _playing = true;
            _ = PlayTaskAsync(task);
        }

        private async Task PlayTaskAsync(PlayTask task)
        {
            bool success = true;
            try
            {
                if (task.Single)
                {
                    ShowOverlay(task.Kicker, task.Title, "", false);
                    bool ok = await _audio.PlayAsync(ResolveAudioPath(task.SingleClip), _cts.Token);
                    if (!ok) success = false;
                }
                else
                {
                    ShowOverlay("PANGGILAN", task.Plate, task.Destination, true);
                    for (int i = 0; i < task.Repeats; i++)
                    {
                        if (_cts.IsCancellationRequested) break;
                        bool seqOk = await PlaySequenceAsync(task.Clips, _cts.Token);
                        if (!seqOk) success = false;
                        if (i < task.Repeats - 1 && _config.RepeatDelayMs > 0)
                        {
                            await Task.Delay(_config.RepeatDelayMs, _cts.Token);
                        }
                    }
                }
            }
            catch (OperationCanceledException)
            {
                success = false;
            }
            catch (Exception ex)
            {
                success = false;
                Log("playback error: " + ex.Message);
            }

            if (task.Command != null)
            {
                _processedCommands.Add(task.Command.Id);
            }
            else if (task.Vehicle != null)
            {
                _processedPlays.Add(task.PlayId);
            }
            SaveState();

            try { await Task.Delay(150, _cts.Token); } catch { }
            HideOverlay();

            try
            {
                if (task.Command != null)
                {
                    await _api.CommandDoneAsync(task.Command.Id, success, success ? null : "playback failed");
                }
                else if (task.Vehicle != null)
                {
                    await _api.VehiclePlayedAsync(task.Vehicle.Id, success, success ? null : "playback failed");
                }
            }
            catch (Exception ex)
            {
                Log("confirm error: " + ex.Message);
            }
            finally
            {
                _playing = false;
            }
        }

        private async Task<bool> PlaySequenceAsync(List<object> clips, CancellationToken ct)
        {
            bool success = true;
            foreach (object step in clips)
            {
                ct.ThrowIfCancellationRequested();
                if (step is int)
                {
                    int delayMs = (int)step;
                    if (delayMs > 0) await Task.Delay(delayMs, ct);
                }
                else if (step is string)
                {
                    bool ok = await _audio.PlayAsync(ResolveAudioPath((string)step), ct);
                    if (!ok) success = false;
                }
            }
            return success;
        }

        private string ResolveAudioPath(string name)
        {
            return Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "audio", name);
        }

        private void ShowOverlay(string kicker, string title, string destination, bool showDestination)
        {
            OverlayKicker.Text = kicker ?? "";
            string text = title ?? "";
            OverlayPlate.Text = text;
            OverlayPlate.FontSize = text.Length > 12 ? 110 : 150;
            if (showDestination)
            {
                OverlayDestinationWrap.Visibility = Visibility.Visible;
                OverlayDestination.Text = destination ?? "";
            }
            else
            {
                OverlayDestinationWrap.Visibility = Visibility.Collapsed;
                OverlayDestination.Text = "";
            }
            Overlay.Visibility = Visibility.Visible;
            _overlayActive = true;
        }

        private void HideOverlay()
        {
            Overlay.Visibility = Visibility.Collapsed;
            _overlayActive = false;
        }

        private void RenderTable(List<Vehicle> items)
        {
            List<Vehicle> list = items ?? new List<Vehicle>();
            string signature = string.Join("|", list.Select(v =>
                (v.Id ?? "") + "\u001f" + v.Plate + "\u001f" + v.Jenis + "\u001f" + v.Result));
            if (signature == _lastTableSignature) return;
            _lastTableSignature = signature;

            RowsPanel.Children.Clear();
            for (int i = 0; i < list.Count; i++)
            {
                RowsPanel.Children.Add(BuildRow(list[i], i));
            }
            EmptyText.Visibility = list.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
            Dispatcher.BeginInvoke(new Action(UpdateScrollBounds), DispatcherPriority.Loaded);
        }

        private static Border BuildRow(Vehicle v, int index)
        {
            Grid row = new Grid();
            foreach (double width in ColumnWidths)
            {
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(width) });
            }

            AddCell(row, 0, (index + 1).ToString(CultureInfo.InvariantCulture), MutedBrush, 50, FontWeights.SemiBold);
            AddCell(row, 1, v.Plate, WhiteBrush, 56, FontWeights.Bold);
            AddCell(row, 2, string.IsNullOrWhiteSpace(v.Jenis) ? "-" : v.Jenis, MutedBrush, 50, FontWeights.SemiBold);

            string result = (v.Result ?? "").Trim();
            string upper = result.ToUpperInvariant();
            SolidColorBrush bg, border, fg;
            if (upper == "PANGGIL")
            {
                bg = BadgePanggilBg; border = BadgePanggilBorder; fg = BadgePanggilFg;
            }
            else if (upper == "LULUS")
            {
                bg = BadgeLulusBg; border = BadgeLulusBorder; fg = BadgeLulusFg;
            }
            else if (upper == "PERBAIKAN" || upper == "TIDAK LULUS")
            {
                bg = BadgePerbaikanBg; border = BadgePerbaikanBorder; fg = BadgePerbaikanFg;
            }
            else
            {
                bg = BadgeLainBg; border = BadgeLainBorder; fg = BadgeLainFg;
            }

            Border badge = new Border
            {
                Background = bg,
                BorderBrush = border,
                BorderThickness = new Thickness(1.5),
                CornerRadius = new CornerRadius(34),
                Padding = new Thickness(32, 14, 32, 14),
                HorizontalAlignment = HorizontalAlignment.Center,
                VerticalAlignment = VerticalAlignment.Center,
                Child = new TextBlock
                {
                    Text = string.IsNullOrWhiteSpace(result) ? "-" : result,
                    Foreground = fg,
                    FontFamily = UiFont,
                    FontSize = 38,
                    FontWeight = FontWeights.Bold,
                },
            };
            Grid.SetColumn(badge, 3);
            row.Children.Add(badge);

            return new Border
            {
                Height = RowHeight,
                Background = index % 2 == 1 ? RowAltBrush : Brushes.Transparent,
                BorderBrush = RowLineBrush,
                BorderThickness = new Thickness(0, 0, 0, 1),
                Child = row,
            };
        }

        private static void AddCell(Grid grid, int column, string text, Brush brush, double fontSize, FontWeight weight)
        {
            TextBlock block = new TextBlock
            {
                Text = text ?? "",
                Foreground = brush,
                FontFamily = UiFont,
                FontSize = fontSize,
                FontWeight = weight,
                VerticalAlignment = VerticalAlignment.Center,
                HorizontalAlignment = HorizontalAlignment.Left,
                TextTrimming = TextTrimming.CharacterEllipsis,
                TextWrapping = TextWrapping.NoWrap,
            };
            Grid.SetColumn(block, column);
            grid.Children.Add(block);
        }

        private void UpdateScrollBounds()
        {
            if (TableViewport == null || RowsPanel == null) return;
            double contentHeight = RowsPanel.Children.Count * RowHeight;
            double viewportHeight = TableViewport.ActualHeight;
            _scrollMax = Math.Max(0, contentHeight - viewportHeight);
            if (_scrollMax <= 0)
            {
                _scrollOffset = 0;
                ScrollTransform.Y = 0;
            }
            else
            {
                if (_scrollOffset > _scrollMax) _scrollOffset = _scrollMax;
                ScrollTransform.Y = -_scrollOffset;
            }
        }

        private void ScrollTimer_Tick(object sender, EventArgs e)
        {
            DateTime now = DateTime.UtcNow;
            double dt = Math.Min(0.1, (now - _lastScrollTick).TotalSeconds);
            _lastScrollTick = now;

            if (!_overlayActive && _scrollMax > 0 && now >= _scrollDwellUntil)
            {
                _scrollOffset += _scrollDirection * _config.ScrollSpeedPxPerSec * dt;
                if (_scrollOffset >= _scrollMax)
                {
                    _scrollOffset = _scrollMax;
                    if (_scrollDirection > 0)
                    {
                        _scrollDirection = -1;
                        _scrollDwellUntil = now.AddMilliseconds(_config.ScrollBottomDwellMs);
                    }
                }
                else if (_scrollOffset <= 0)
                {
                    _scrollOffset = 0;
                    _scrollDirection = 1;
                }
                ScrollTransform.Y = -_scrollOffset;
            }
        }

        private sealed class PlayTask
        {
            public bool Single { get; set; }
            public string SingleClip { get; set; }
            public string Kicker { get; set; }
            public string Title { get; set; }
            public string Plate { get; set; }
            public string Destination { get; set; }
            public List<object> Clips { get; set; }
            public int Repeats { get; set; }
            public Vehicle Vehicle { get; set; }
            public string PlayId { get; set; }
            public Command Command { get; set; }
        }
    }
}
