# x3.xem: a do-nothing replacement for the XIGNCODE3 loader. See x3_stub.c.
enable_language(RC)
add_library(x3_stub SHARED x3_stub.c x3_stub.def x3_stub.rc)
set_target_properties(x3_stub PROPERTIES
    OUTPUT_NAME "x3"
    PREFIX ""
    SUFFIX ".xem"
    MSVC_RUNTIME_LIBRARY "MultiThreaded")
target_compile_options(x3_stub PRIVATE /W4 /GS- /O1)
target_link_options(x3_stub PRIVATE /NODEFAULTLIB /ENTRY:DllMain /DYNAMICBASE /NXCOMPAT /SAFESEH:NO /OPT:REF /OPT:ICF /DEBUG:NONE /Brepro)
target_link_libraries(x3_stub PRIVATE kernel32)
