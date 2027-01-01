//go:build amd64 || arm64

package window

import "github.com/ebitengine/purego"

// GTK owns all widgets. Go retains only opaque handles and signal IDs.
type ptr = uintptr

var (
	gtk_label_set_line_wrap_mode              func(ptr, int32)
	gtk_widget_set_sensitive                  func(ptr, int32)
	gtk_button_set_label                      func(ptr, string)
	gtk_combo_box_get_active                  func(ptr) int32
	gtk_combo_box_set_active                  func(ptr, int32)
	gtk_combo_box_text_append_text            func(ptr, string)
	gtk_combo_box_text_new                    func() ptr
	g_set_prgname                             func(string)
	g_list_append                             func(ptr, ptr) ptr
	g_memory_input_stream_new_from_data       func(*byte, int64, ptr) ptr
	gdk_pixbuf_new_from_stream                func(ptr, ptr, ptr) ptr
	gtk_window_set_default_icon_list          func(ptr)
	gtk_init_check                            func(ptr, ptr) int32
	gtk_window_new                            func(int32) ptr
	gtk_window_set_title                      func(ptr, string)
	gtk_window_set_default_size               func(ptr, int32, int32)
	gtk_window_present                        func(ptr)
	gtk_widget_get_allocated_width            func(ptr) int32
	gtk_widget_set_visible                    func(ptr, int32)
	gtk_window_set_urgency_hint               func(ptr, int32)
	gtk_window_has_toplevel_focus             func(ptr) int32
	gtk_widget_show_all                       func(ptr)
	gtk_widget_destroy                        func(ptr)
	gtk_widget_set_name                       func(ptr, string)
	gtk_widget_set_size_request               func(ptr, int32, int32)
	gtk_widget_grab_focus                     func(ptr)
	gtk_widget_set_halign                     func(ptr, int32)
	gtk_widget_set_valign                     func(ptr, int32)
	gtk_container_add                         func(ptr, ptr)
	gtk_container_set_border_width            func(ptr, uint32)
	gtk_box_new                               func(int32, int32) ptr
	gtk_box_pack_start                        func(ptr, ptr, int32, int32, uint32)
	gtk_label_new                             func(string) ptr
	gtk_label_set_text                        func(ptr, string)
	gtk_label_set_xalign                      func(ptr, float32)
	gtk_label_set_ellipsize                   func(ptr, int32)
	gtk_label_set_line_wrap                   func(ptr, int32)
	gtk_label_set_max_width_chars             func(ptr, int32)
	gtk_button_new_with_mnemonic              func(string) ptr
	gtk_button_new                            func() ptr
	gtk_entry_new                             func() ptr
	gtk_entry_get_text                        func(ptr) string
	gtk_entry_set_text                        func(ptr, string)
	gtk_entry_set_visibility                  func(ptr, int32)
	gtk_entry_set_placeholder_text            func(ptr, string)
	gtk_entry_set_input_hints                 func(ptr, int32)
	gtk_check_button_new_with_mnemonic        func(string) ptr
	gtk_toggle_button_get_active              func(ptr) int32
	gtk_scrolled_window_new                   func(ptr, ptr) ptr
	gtk_scrolled_window_set_policy            func(ptr, int32, int32)
	gtk_css_provider_new                      func() ptr
	gtk_css_provider_load_from_data           func(ptr, string, int64, ptr) int32
	gtk_style_context_add_provider_for_screen func(ptr, ptr, uint32)
	gdk_screen_get_default                    func() ptr
	gdk_atom_intern                           func(string, int32) ptr
	gtk_clipboard_get                         func(ptr) ptr
	gtk_clipboard_set_text                    func(ptr, string, int32)
	gtk_clipboard_clear                       func(ptr)
	g_signal_connect_data                     func(ptr, string, ptr, ptr, ptr, int32) uint64
	g_timeout_add                             func(uint32, ptr, ptr) uint32
	gtk_main                                  func()
	gtk_file_chooser_native_new               func(string, ptr, int32, string, string) ptr
	gtk_native_dialog_run                     func(ptr) int32
	gtk_native_dialog_destroy                 func(ptr)
	gtk_file_chooser_get_filename             func(ptr) ptr
	g_free                                    func(ptr)
	g_strstr_len                              func(ptr, int64, string) string
	gdk_event_get_keyval                      func(ptr, *uint32) int32
	gdk_event_get_state                       func(ptr, *uint32) int32
)

func bind() (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	lib, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return false
	}
	purego.RegisterLibFunc(&gtk_combo_box_text_new, lib, "gtk_combo_box_text_new")
	purego.RegisterLibFunc(&gtk_combo_box_text_append_text, lib, "gtk_combo_box_text_append_text")
	purego.RegisterLibFunc(&gtk_combo_box_set_active, lib, "gtk_combo_box_set_active")
	purego.RegisterLibFunc(&gtk_combo_box_get_active, lib, "gtk_combo_box_get_active")
	purego.RegisterLibFunc(&gtk_button_set_label, lib, "gtk_button_set_label")
	purego.RegisterLibFunc(&gtk_widget_set_sensitive, lib, "gtk_widget_set_sensitive")
	purego.RegisterLibFunc(&gtk_label_set_line_wrap_mode, lib, "gtk_label_set_line_wrap_mode")
	purego.RegisterLibFunc(&gtk_init_check, lib, "gtk_init_check")
	purego.RegisterLibFunc(&gtk_window_new, lib, "gtk_window_new")
	purego.RegisterLibFunc(&gtk_window_set_title, lib, "gtk_window_set_title")
	purego.RegisterLibFunc(&gtk_window_set_default_size, lib, "gtk_window_set_default_size")
	purego.RegisterLibFunc(&gtk_window_present, lib, "gtk_window_present")
	purego.RegisterLibFunc(&gtk_widget_get_allocated_width, lib, "gtk_widget_get_allocated_width")
	purego.RegisterLibFunc(&gtk_widget_set_visible, lib, "gtk_widget_set_visible")
	purego.RegisterLibFunc(&gtk_window_set_urgency_hint, lib, "gtk_window_set_urgency_hint")
	purego.RegisterLibFunc(&gtk_window_has_toplevel_focus, lib, "gtk_window_has_toplevel_focus")
	purego.RegisterLibFunc(&gtk_widget_show_all, lib, "gtk_widget_show_all")
	purego.RegisterLibFunc(&gtk_widget_destroy, lib, "gtk_widget_destroy")
	purego.RegisterLibFunc(&gtk_widget_set_name, lib, "gtk_widget_set_name")
	purego.RegisterLibFunc(&gtk_widget_set_size_request, lib, "gtk_widget_set_size_request")
	purego.RegisterLibFunc(&gtk_widget_grab_focus, lib, "gtk_widget_grab_focus")
	purego.RegisterLibFunc(&gtk_widget_set_halign, lib, "gtk_widget_set_halign")
	purego.RegisterLibFunc(&gtk_widget_set_valign, lib, "gtk_widget_set_valign")
	purego.RegisterLibFunc(&gtk_container_add, lib, "gtk_container_add")
	purego.RegisterLibFunc(&gtk_container_set_border_width, lib, "gtk_container_set_border_width")
	purego.RegisterLibFunc(&gtk_box_new, lib, "gtk_box_new")
	purego.RegisterLibFunc(&gtk_box_pack_start, lib, "gtk_box_pack_start")
	purego.RegisterLibFunc(&gtk_label_new, lib, "gtk_label_new")
	purego.RegisterLibFunc(&gtk_label_set_text, lib, "gtk_label_set_text")
	purego.RegisterLibFunc(&gtk_label_set_xalign, lib, "gtk_label_set_xalign")
	purego.RegisterLibFunc(&gtk_label_set_ellipsize, lib, "gtk_label_set_ellipsize")
	purego.RegisterLibFunc(&gtk_label_set_max_width_chars, lib, "gtk_label_set_max_width_chars")
	purego.RegisterLibFunc(&gtk_label_set_line_wrap, lib, "gtk_label_set_line_wrap")
	purego.RegisterLibFunc(&gtk_button_new_with_mnemonic, lib, "gtk_button_new_with_mnemonic")
	purego.RegisterLibFunc(&gtk_button_new, lib, "gtk_button_new")
	purego.RegisterLibFunc(&gtk_entry_new, lib, "gtk_entry_new")
	purego.RegisterLibFunc(&gtk_entry_get_text, lib, "gtk_entry_get_text")
	purego.RegisterLibFunc(&gtk_entry_set_text, lib, "gtk_entry_set_text")
	purego.RegisterLibFunc(&gtk_entry_set_visibility, lib, "gtk_entry_set_visibility")
	purego.RegisterLibFunc(&gtk_entry_set_placeholder_text, lib, "gtk_entry_set_placeholder_text")
	purego.RegisterLibFunc(&gtk_entry_set_input_hints, lib, "gtk_entry_set_input_hints")
	purego.RegisterLibFunc(&gtk_check_button_new_with_mnemonic, lib, "gtk_check_button_new_with_mnemonic")
	purego.RegisterLibFunc(&gtk_toggle_button_get_active, lib, "gtk_toggle_button_get_active")
	purego.RegisterLibFunc(&gtk_scrolled_window_new, lib, "gtk_scrolled_window_new")
	purego.RegisterLibFunc(&gtk_scrolled_window_set_policy, lib, "gtk_scrolled_window_set_policy")
	purego.RegisterLibFunc(&gtk_css_provider_new, lib, "gtk_css_provider_new")
	purego.RegisterLibFunc(&gtk_css_provider_load_from_data, lib, "gtk_css_provider_load_from_data")
	purego.RegisterLibFunc(&gtk_style_context_add_provider_for_screen, lib, "gtk_style_context_add_provider_for_screen")
	purego.RegisterLibFunc(&gdk_screen_get_default, lib, "gdk_screen_get_default")
	purego.RegisterLibFunc(&gdk_atom_intern, lib, "gdk_atom_intern")
	purego.RegisterLibFunc(&gtk_clipboard_get, lib, "gtk_clipboard_get")
	purego.RegisterLibFunc(&gtk_clipboard_set_text, lib, "gtk_clipboard_set_text")
	purego.RegisterLibFunc(&gtk_clipboard_clear, lib, "gtk_clipboard_clear")
	purego.RegisterLibFunc(&g_signal_connect_data, lib, "g_signal_connect_data")
	purego.RegisterLibFunc(&g_timeout_add, lib, "g_timeout_add")
	purego.RegisterLibFunc(&gtk_main, lib, "gtk_main")
	purego.RegisterLibFunc(&gtk_file_chooser_native_new, lib, "gtk_file_chooser_native_new")
	purego.RegisterLibFunc(&gtk_native_dialog_run, lib, "gtk_native_dialog_run")
	purego.RegisterLibFunc(&gtk_native_dialog_destroy, lib, "gtk_native_dialog_destroy")
	purego.RegisterLibFunc(&gtk_file_chooser_get_filename, lib, "gtk_file_chooser_get_filename")
	purego.RegisterLibFunc(&g_free, lib, "g_free")
	purego.RegisterLibFunc(&g_strstr_len, lib, "g_strstr_len")
	purego.RegisterLibFunc(&gdk_event_get_keyval, lib, "gdk_event_get_keyval")
	purego.RegisterLibFunc(&gdk_event_get_state, lib, "gdk_event_get_state")
	purego.RegisterLibFunc(&g_set_prgname, lib, "g_set_prgname")
	purego.RegisterLibFunc(&g_list_append, lib, "g_list_append")
	purego.RegisterLibFunc(&g_memory_input_stream_new_from_data, lib, "g_memory_input_stream_new_from_data")
	purego.RegisterLibFunc(&gdk_pixbuf_new_from_stream, lib, "gdk_pixbuf_new_from_stream")
	purego.RegisterLibFunc(&gtk_window_set_default_icon_list, lib, "gtk_window_set_default_icon_list")
	// The desktop finds the menu entry, and with it the icon, by this name.
	g_set_prgname("yggdrasil")
	return gtk_init_check(0, 0) != 0
}
