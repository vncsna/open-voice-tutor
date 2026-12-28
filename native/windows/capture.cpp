// Windows Graphics Capture bridge. Built with the Windows SDK and /MT.
#include <windows.h>
#include <roapi.h>
#include <windows.graphics.capture.interop.h>
#include <windows.graphics.directx.direct3d11.interop.h>
#include <d3d11.h>
#include <dxgi.h>
#include <winrt/base.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Graphics.Capture.h>
#include <winrt/Windows.Graphics.DirectX.h>
#include <winrt/Windows.Graphics.DirectX.Direct3D11.h>
#include <winrt/Windows.Foundation.Metadata.h>
#include <cstdlib>
#include <cstdio>

using namespace winrt;
using namespace winrt::Windows::Graphics::Capture;
using namespace winrt::Windows::Graphics::DirectX;
using namespace winrt::Windows::Graphics::DirectX::Direct3D11;

struct RoScope {
 HRESULT result = RoInitialize(RO_INIT_MULTITHREADED);
 ~RoScope() { if (SUCCEEDED(result)) RoUninitialize(); }
};

extern "C" __declspec(dllexport) void vt_free(void *p) { free(p); }

extern "C" __declspec(dllexport) int vt_capture(int active, unsigned char **pixels,
    int *width, int *height, char *message, int capacity) {
 RoScope apartment;
 HRESULT init = apartment.result;
 HANDLE ready = nullptr;
 try {
  if (FAILED(init) && init != RPC_E_CHANGED_MODE) check_hresult(init);
  if (!GraphicsCaptureSession::IsSupported()) throw hresult_error(E_NOTIMPL, L"Graphics Capture unavailable");
  auto interop = get_activation_factory<GraphicsCaptureItem, IGraphicsCaptureItemInterop>();
  GraphicsCaptureItem item{nullptr};
  if (active) {
   HWND window = GetForegroundWindow();
   if (!window) throw hresult_error(E_FAIL, L"No foreground window");
   check_hresult(interop->CreateForWindow(window, guid_of<GraphicsCaptureItem>(), put_abi(item)));
  } else {
   POINT point = {0,0};
   HMONITOR monitor = MonitorFromPoint(point, MONITOR_DEFAULTTOPRIMARY);
   check_hresult(interop->CreateForMonitor(monitor, guid_of<GraphicsCaptureItem>(), put_abi(item)));
  }
  com_ptr<ID3D11Device> device;
  com_ptr<ID3D11DeviceContext> dc;
  D3D_FEATURE_LEVEL level;
  check_hresult(D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr,
      D3D11_CREATE_DEVICE_BGRA_SUPPORT, nullptr, 0, D3D11_SDK_VERSION,
      device.put(), &level, dc.put()));
  auto dxgi = device.as<IDXGIDevice>();
  com_ptr<IInspectable> inspectable;
  check_hresult(CreateDirect3D11DeviceFromDXGIDevice(dxgi.get(), inspectable.put()));
  auto d3d = inspectable.as<IDirect3DDevice>();
  auto size = item.Size();
  if (size.Width <= 0 || size.Height <= 0 || size.Width > 16384 || size.Height > 16384)
   throw hresult_error(E_INVALIDARG, L"Invalid capture dimensions");
  auto pool = Direct3D11CaptureFramePool::CreateFreeThreaded(d3d,
      DirectXPixelFormat::B8G8R8A8UIntNormalized, 2, size);
  ready = CreateEventW(nullptr, FALSE, FALSE, nullptr);
  if (!ready) throw_last_error();
  auto token = pool.FrameArrived([ready](auto const &, auto const &) { SetEvent(ready); });
  auto session = pool.CreateCaptureSession(item);
  if (winrt::Windows::Foundation::Metadata::ApiInformation::IsPropertyPresent(
      L"Windows.Graphics.Capture.GraphicsCaptureSession", L"IsCursorCaptureEnabled"))
   session.IsCursorCaptureEnabled(false);
  session.StartCapture();
  Direct3D11CaptureFrame frame{nullptr};
  for (int i=0; i<3 && !frame; ++i) {
   if (WaitForSingleObject(ready, 5000) != WAIT_OBJECT_0) break;
   frame = pool.TryGetNextFrame();
  }
  if (!frame) throw hresult_error(HRESULT_FROM_WIN32(ERROR_TIMEOUT), L"Capture timed out");
  auto access = frame.Surface().as<::Windows::Graphics::DirectX::Direct3D11::IDirect3DDxgiInterfaceAccess>();
  com_ptr<ID3D11Texture2D> texture;
  check_hresult(access->GetInterface(__uuidof(ID3D11Texture2D), texture.put_void()));
  D3D11_TEXTURE2D_DESC desc;
  texture->GetDesc(&desc);
  desc.Usage = D3D11_USAGE_STAGING; desc.BindFlags = 0;
  desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ; desc.MiscFlags = 0;
  com_ptr<ID3D11Texture2D> staging;
  check_hresult(device->CreateTexture2D(&desc, nullptr, staging.put()));
  dc->CopyResource(staging.get(), texture.get());
  D3D11_MAPPED_SUBRESOURCE mapped;
  check_hresult(dc->Map(staging.get(), 0, D3D11_MAP_READ, 0, &mapped));
  auto contentSize = frame.ContentSize();
  int w = (int)desc.Width < contentSize.Width ? (int)desc.Width : contentSize.Width;
  int h = (int)desc.Height < contentSize.Height ? (int)desc.Height : contentSize.Height;
  unsigned char *buf = (w > 0 && h > 0 && w <= 16384 && h <= 16384) ?
      (unsigned char *)malloc((size_t)w*h*4) : nullptr;
  if (buf) {
   for (int y=0; y<h; ++y) {
    auto src = (unsigned char const *)mapped.pData + y*mapped.RowPitch;
    auto dst = buf + (size_t)y*w*4;
    for (int x=0; x<w; ++x) {
     dst[4*x] = src[4*x+2]; dst[4*x+1] = src[4*x+1];
     dst[4*x+2] = src[4*x]; dst[4*x+3] = 255;
    }
   }
  }
  dc->Unmap(staging.get(), 0);
  frame.Close(); session.Close(); pool.FrameArrived(token); pool.Close();
  if (!buf) throw hresult_error(E_OUTOFMEMORY, L"Cannot allocate capture");
  *pixels = buf; *width = w; *height = h;
  CloseHandle(ready);
  return 0;
 } catch (hresult_error const &e) {
  auto text = to_string(e.message());
  snprintf(message, capacity, "%s (0x%08lx)", text.c_str(), (unsigned long)e.code().value);
 } catch (...) {
  snprintf(message, capacity, "Windows Graphics Capture failed");
 }
 if (ready) CloseHandle(ready);
 return 1;
}
