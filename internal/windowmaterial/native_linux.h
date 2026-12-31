#pragma once

// Paints the page's color behind the web view of a window until WebKit draws its first frame. On the UI thread; once for each window, further calls do nothing.
void ovBackWebView(void *window);
