# See "Serial MIDI" in docs/guide.md for how to build it.

cmake_minimum_required(VERSION 3.20)

if(NOT PICO_BOARD AND NOT DEFINED ENV{PICO_BOARD})
  set(PICO_BOARD pico2)
endif()
include($ENV{PICO_SDK_PATH}/external/pico_sdk_import.cmake)

project(hidi-serial C CXX ASM)
set(CMAKE_C_STANDARD 11)
pico_sdk_init()

add_executable(hidi-serial main.c)
target_include_directories(hidi-serial PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
target_compile_options(hidi-serial PRIVATE -Wall -Wextra)
target_link_libraries(hidi-serial pico_stdlib pico_unique_id hardware_uart hardware_irq tinyusb_device)
pico_add_extra_outputs(hidi-serial)
