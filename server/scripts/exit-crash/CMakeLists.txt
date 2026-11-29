cmake_minimum_required(VERSION 3.20)
project(unload C)
set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded")
add_executable(unload unload.c)
