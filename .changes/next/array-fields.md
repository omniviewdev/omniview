---
kind: new
area: sdk
title: Single fields of array items
audience: plugin-author
---

A list can now read single fields of each item in an array, such as `/spec/containers/*/name`. If your plugin uses this, set its minimum Omniview version to 0.38.0, because 0.37.0 leaves out the whole array.
