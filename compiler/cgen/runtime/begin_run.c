
static void chd_begin_run(uint64_t cost) {
    chd_open = 0;
    chd_top = 0;
    CHD_STACK_COUNTER = cost;
}
